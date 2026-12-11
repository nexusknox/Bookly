package storage_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/storage"
)

func newDir(t *testing.T, max int64) *storage.ImageDir {
	t.Helper()
	d, err := storage.NewImageDir(t.TempDir(), max)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 40, 30)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// webpLossless builds a minimal VP8L header for a w×h image.
func webpLossless(w, h int) []byte {
	b := make([]byte, 30)
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], 22)
	copy(b[8:], "WEBPVP8L")
	binary.LittleEndian.PutUint32(b[16:], 10)
	b[20] = 0x2f
	binary.LittleEndian.PutUint32(b[21:], uint32(w-1)|uint32(h-1)<<14)
	return b
}

func files(t *testing.T, d *storage.ImageDir) []string {
	t.Helper()
	entries, err := os.ReadDir(d.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestSaveAcceptsImages(t *testing.T) {
	d := newDir(t, 1<<20)
	cases := []struct {
		name string
		data []byte
		ct   string
		ext  string
		w, h int
	}{
		{"png", pngBytes(t, 64, 32), "image/png", ".png", 64, 32},
		{"jpeg", jpegBytes(t), "image/jpeg", ".jpg", 40, 30},
		{"webp", webpLossless(300, 200), "image/webp", ".webp", 300, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			img, err := d.Save(bytes.NewReader(c.data))
			if err != nil {
				t.Fatal(err)
			}
			if img.ContentType != c.ct || !strings.HasSuffix(img.Filename, c.ext) || !storage.ValidName(img.Filename) {
				t.Errorf("saved %+v", img)
			}
			if img.Width != c.w || img.Height != c.h || img.Size != int64(len(c.data)) {
				t.Errorf("metadata %+v", img)
			}
			got, err := os.ReadFile(filepath.Join(d.Dir(), img.Filename))
			if err != nil || !bytes.Equal(got, c.data) {
				t.Errorf("stored bytes differ: %v", err)
			}
		})
	}
	if n := len(files(t, d)); n != 3 {
		t.Errorf("%d files on disk, want 3 (no temp files left)", n)
	}
}

func TestSaveRejectsBadUploads(t *testing.T) {
	var gifBuf bytes.Buffer
	gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 2, 2), []color.Color{color.Black}), nil)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	html := []byte("<html><script>alert(1)</script></html>")
	truncatedPNG := pngBytes(t, 10, 10)[:20]

	d := newDir(t, 2048)
	cases := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, storage.ErrEmptyFile},
		{"too large", bytes.Repeat([]byte{0}, 2049), storage.ErrTooLarge},
		{"gif", gifBuf.Bytes(), storage.ErrUnsupportedImage},
		{"svg", svg, storage.ErrUnsupportedImage},
		{"html", html, storage.ErrUnsupportedImage},
		{"truncated png", truncatedPNG, storage.ErrUnsupportedImage},
		{"oversized dimensions", pngBytes(t, storage.MaxImageSide+1, 1), storage.ErrImageDimensions},
		{"oversized webp", webpLossless(storage.MaxImageSide+1, 10), storage.ErrImageDimensions},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := d.Save(bytes.NewReader(c.data)); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
	if left := files(t, d); len(left) != 0 {
		t.Errorf("rejected uploads left files behind: %v", left)
	}
}

func TestDelete(t *testing.T) {
	d := newDir(t, 1<<20)
	img, err := d.Save(bytes.NewReader(pngBytes(t, 4, 4)))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(img.Filename); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(img.Filename); err != nil {
		t.Errorf("deleting a missing file should be a no-op: %v", err)
	}
	if err := d.Delete("../secret.png"); err == nil {
		t.Error("path traversal must be rejected")
	}
}

func TestHandlerServesOnlyStoredNames(t *testing.T) {
	d := newDir(t, 1<<20)
	img, err := d.Save(bytes.NewReader(pngBytes(t, 4, 4)))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d.Dir(), "notes.txt"), []byte("secret"), 0o600)

	mux := http.NewServeMux()
	mux.Handle("GET /uploads/{name}", d.Handler())

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/uploads/"+img.Filename, nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("serve: %d %v", rec.Code, rec.Header())
	}
	for _, p := range []string{"/uploads/notes.txt", "/uploads/..%2Fnotes.txt", "/uploads/ffffffffffffffffffffffffffffffff.png"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, rec.Code)
		}
	}
}
