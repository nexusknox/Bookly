// Package storage keeps uploaded business images on the local file system.
//
// Uploaded bytes are never trusted: the content type is detected from the
// file contents (the client's file name and Content-Type header are
// ignored), only JPEG, PNG and WebP are accepted, JPEG and PNG headers are
// decoded to check their dimensions, and every file is stored under a
// random server-generated name.
package storage

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // register decoders for image.DecodeConfig
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

// Upload errors. Callers turn these into user-facing validation messages.
var (
	ErrEmptyFile        = errors.New("file is empty")
	ErrTooLarge         = errors.New("file is too large")
	ErrUnsupportedImage = errors.New("unsupported image type")
	ErrImageDimensions  = errors.New("image dimensions out of range")
)

// MaxImageSide is the largest width or height accepted, which also bounds
// the memory any later image processing could need.
const MaxImageSide = 8000

var extensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

var nameRe = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png|webp)$`)

// ValidName reports whether name has the form of a stored file name. It
// guards every file system access, so names containing path separators or
// ".." can never reach the disk.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// SavedImage describes a stored file.
type SavedImage struct {
	Filename    string
	ContentType string
	Size        int64
	Width       int
	Height      int
}

// ImageDir stores images in a single directory.
type ImageDir struct {
	dir      string
	maxBytes int64
}

// NewImageDir creates dir if needed. Files larger than maxBytes are rejected.
func NewImageDir(dir string, maxBytes int64) (*ImageDir, error) {
	if maxBytes <= 0 {
		return nil, errors.New("storage: max upload size must be positive")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve %s: %w", dir, err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("storage: create %s: %w", abs, err)
	}
	return &ImageDir{dir: abs, maxBytes: maxBytes}, nil
}

// Dir returns the absolute storage directory.
func (d *ImageDir) Dir() string { return d.dir }

// MaxBytes returns the per-file size limit.
func (d *ImageDir) MaxBytes() int64 { return d.maxBytes }

// Save validates the image read from r and stores it under a new random
// name. Nothing is left on disk when validation fails.
func (d *ImageDir) Save(r io.Reader) (*SavedImage, error) {
	tmp, err := os.CreateTemp(d.dir, ".upload-*")
	if err != nil {
		return nil, fmt.Errorf("storage: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		tmp.Close()
		if !keep {
			os.Remove(tmpName)
		}
	}()

	n, err := io.Copy(tmp, io.LimitReader(r, d.maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("storage: write upload: %w", err)
	}
	switch {
	case n == 0:
		return nil, ErrEmptyFile
	case n > d.maxBytes:
		return nil, ErrTooLarge
	}

	img, err := inspect(tmp)
	if err != nil {
		return nil, err
	}
	img.Size = n

	name, err := randomName(extensions[img.ContentType])
	if err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("storage: close upload: %w", err)
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return nil, fmt.Errorf("storage: chmod upload: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(d.dir, name)); err != nil {
		return nil, fmt.Errorf("storage: store upload: %w", err)
	}
	keep = true
	img.Filename = name
	return img, nil
}

// inspect sniffs the content type and reads the image dimensions.
func inspect(f *os.File) (*SavedImage, error) {
	head := make([]byte, 512)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("storage: read upload: %w", err)
	}
	head = head[:n]
	contentType := http.DetectContentType(head)
	if _, ok := extensions[contentType]; !ok {
		return nil, ErrUnsupportedImage
	}

	var w, h int
	if contentType == "image/webp" {
		w, h, err = webpSize(head)
	} else {
		var cfg image.Config
		cfg, _, err = image.DecodeConfig(io.NewSectionReader(f, 0, 1<<62))
		w, h = cfg.Width, cfg.Height
	}
	if err != nil {
		return nil, ErrUnsupportedImage
	}
	if w < 1 || h < 1 || w > MaxImageSide || h > MaxImageSide {
		return nil, ErrImageDimensions
	}
	return &SavedImage{ContentType: contentType, Width: w, Height: h}, nil
}

// webpSize reads the canvas size from a WebP header (lossy VP8, lossless
// VP8L or extended VP8X), since the standard library has no WebP decoder.
func webpSize(b []byte) (int, int, error) {
	bad := errors.New("malformed webp")
	if len(b) < 30 || !bytes.Equal(b[0:4], []byte("RIFF")) || !bytes.Equal(b[8:12], []byte("WEBP")) {
		return 0, 0, bad
	}
	switch string(b[12:16]) {
	case "VP8 ":
		// Frame tag (3 bytes) then start code 9d 01 2a, then 14-bit sizes.
		if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
			return 0, 0, bad
		}
		w := int(binary.LittleEndian.Uint16(b[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(b[28:30]) & 0x3fff)
		return w, h, nil
	case "VP8L":
		if b[20] != 0x2f {
			return 0, 0, bad
		}
		bits := binary.LittleEndian.Uint32(b[21:25])
		return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, nil
	case "VP8X":
		w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
		h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
		return w + 1, h + 1, nil
	}
	return 0, 0, bad
}

func randomName(ext string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("storage: random name: %w", err)
	}
	return hex.EncodeToString(b[:]) + ext, nil
}

// Delete removes a stored file. Missing files are not an error.
func (d *ImageDir) Delete(name string) error {
	if !ValidName(name) {
		return fmt.Errorf("storage: invalid file name %q", name)
	}
	err := os.Remove(filepath.Join(d.dir, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("storage: delete %s: %w", name, err)
	}
	return nil
}

// Handler serves stored files. Mount it on a route pattern with a {name}
// wildcard, such as "GET /uploads/{name}". Only names in the format produced
// by Save are served, so paths and directory listings are impossible.
func (d *ImageDir) Handler() http.Handler {
	fsys := os.DirFS(d.dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !ValidName(name) {
			http.NotFound(w, r)
			return
		}
		ext := filepath.Ext(name)
		for ct, e := range extensions {
			if e == ext {
				w.Header().Set("Content-Type", ct)
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// File names are random and never reused, so they can be cached for long.
		w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		http.ServeFileFS(w, r, fsys, name)
	})
}
