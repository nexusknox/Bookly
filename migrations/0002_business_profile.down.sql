DROP INDEX IF EXISTS businesses_active_city_idx;
DROP INDEX IF EXISTS businesses_active_name_idx;

ALTER TABLE businesses
    DROP CONSTRAINT IF EXISTS businesses_field_lengths_check,
    DROP CONSTRAINT IF EXISTS businesses_logo_filename_check,
    DROP CONSTRAINT IF EXISTS businesses_currency_check,
    DROP CONSTRAINT IF EXISTS businesses_category_check;

ALTER TABLE businesses
    DROP COLUMN IF EXISTS logo_filename,
    DROP COLUMN IF EXISTS currency,
    DROP COLUMN IF EXISTS postal_code,
    DROP COLUMN IF EXISTS region,
    DROP COLUMN IF EXISTS website;
