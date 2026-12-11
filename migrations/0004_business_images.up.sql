-- Phase 2: gallery images uploaded by business owners. The files live on
-- disk in BUSINESS_IMAGE_DIR; this table records their metadata.

CREATE TABLE business_images (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id  BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    filename     TEXT        NOT NULL,
    content_type TEXT        NOT NULL,
    size_bytes   BIGINT      NOT NULL,
    width        INTEGER     NOT NULL DEFAULT 0,
    height       INTEGER     NOT NULL DEFAULT 0,
    caption      TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT business_images_filename_check     CHECK (filename ~ '^[0-9a-f]{32}\.(jpg|png|webp)$'),
    CONSTRAINT business_images_content_type_check CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp')),
    CONSTRAINT business_images_size_check         CHECK (size_bytes > 0),
    CONSTRAINT business_images_dimensions_check   CHECK (width >= 0 AND height >= 0),
    CONSTRAINT business_images_caption_check      CHECK (length(caption) <= 200)
);

CREATE UNIQUE INDEX business_images_filename_key ON business_images (filename);
CREATE INDEX business_images_business_id_idx ON business_images (business_id, created_at, id);

CREATE TRIGGER business_images_set_updated_at
    BEFORE UPDATE ON business_images
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
