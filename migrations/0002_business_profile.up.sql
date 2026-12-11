-- Phase 2: richer business profiles (contact, location, currency, logo) and
-- the constraints and indexes used by the public directory.

ALTER TABLE businesses
    ADD COLUMN website       TEXT NOT NULL DEFAULT '',
    ADD COLUMN region        TEXT NOT NULL DEFAULT '',
    ADD COLUMN postal_code   TEXT NOT NULL DEFAULT '',
    ADD COLUMN currency      TEXT NOT NULL DEFAULT 'USD',
    ADD COLUMN logo_filename TEXT NOT NULL DEFAULT '';

ALTER TABLE businesses
    ADD CONSTRAINT businesses_category_check
        CHECK (category ~ '^[a-z0-9]+(_[a-z0-9]+)*$' AND length(category) <= 40),
    ADD CONSTRAINT businesses_currency_check
        CHECK (currency ~ '^[A-Z]{3}$'),
    -- Logos are stored under a random server-generated name, never the
    -- client's file name.
    ADD CONSTRAINT businesses_logo_filename_check
        CHECK (logo_filename = '' OR logo_filename ~ '^[0-9a-f]{32}\.(jpg|png|webp)$'),
    ADD CONSTRAINT businesses_field_lengths_check
        CHECK (length(description) <= 2000
           AND length(email) <= 254
           AND length(phone) <= 30
           AND length(website) <= 200
           AND length(address) <= 200
           AND length(city) <= 100
           AND length(region) <= 100
           AND length(postal_code) <= 20
           AND length(country) <= 100
           AND length(timezone) BETWEEN 1 AND 64);

-- The public directory lists only active businesses, ordered by name.
CREATE INDEX businesses_active_name_idx ON businesses (lower(name), id) WHERE status = 'active';
CREATE INDEX businesses_active_city_idx ON businesses (lower(city)) WHERE status = 'active';
