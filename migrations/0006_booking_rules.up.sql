-- Phase 3: per-business booking restrictions used by the availability
-- engine.
--
--   min_notice_minutes     how long before an appointment it must be booked
--   max_advance_days       how many days ahead customers may book
--   slot_interval_minutes  spacing of the start times offered to customers

ALTER TABLE businesses
    ADD COLUMN min_notice_minutes    INTEGER NOT NULL DEFAULT 60,
    ADD COLUMN max_advance_days      INTEGER NOT NULL DEFAULT 60,
    ADD COLUMN slot_interval_minutes INTEGER NOT NULL DEFAULT 15;

ALTER TABLE businesses
    ADD CONSTRAINT businesses_booking_rules_check
        CHECK (min_notice_minutes BETWEEN 0 AND 43200
           AND max_advance_days BETWEEN 1 AND 730
           AND slot_interval_minutes BETWEEN 5 AND 240);
