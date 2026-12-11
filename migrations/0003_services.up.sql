-- Phase 2: services offered by a business.
--
-- Prices are stored in minor units (cents) of the business's currency to
-- avoid floating point rounding. Durations and buffers are whole minutes.

CREATE TABLE services (
    id                    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id           BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    name                  TEXT        NOT NULL,
    description           TEXT        NOT NULL DEFAULT '',
    price_cents           BIGINT      NOT NULL,
    duration_minutes      INTEGER     NOT NULL,
    buffer_before_minutes INTEGER     NOT NULL DEFAULT 0,
    buffer_after_minutes  INTEGER     NOT NULL DEFAULT 0,
    is_active             BOOLEAN     NOT NULL DEFAULT true,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT services_name_check        CHECK (length(name) BETWEEN 1 AND 120),
    CONSTRAINT services_description_check CHECK (length(description) <= 2000),
    CONSTRAINT services_price_check       CHECK (price_cents BETWEEN 0 AND 100000000),
    CONSTRAINT services_duration_check    CHECK (duration_minutes BETWEEN 5 AND 720),
    CONSTRAINT services_buffer_check      CHECK (buffer_before_minutes BETWEEN 0 AND 240
                                             AND buffer_after_minutes BETWEEN 0 AND 240)
);

-- A business cannot list two services with the same name (case-insensitive).
-- The index also serves lookups by business_id.
CREATE UNIQUE INDEX services_business_name_key ON services (business_id, lower(name));
-- Public profile pages list only active services.
CREATE INDEX services_active_idx ON services (business_id, lower(name)) WHERE is_active;

CREATE TRIGGER services_set_updated_at
    BEFORE UPDATE ON services
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
