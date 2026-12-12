ALTER TABLE businesses DROP CONSTRAINT IF EXISTS businesses_booking_rules_check;

ALTER TABLE businesses
    DROP COLUMN IF EXISTS slot_interval_minutes,
    DROP COLUMN IF EXISTS max_advance_days,
    DROP COLUMN IF EXISTS min_notice_minutes;
