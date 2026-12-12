-- Phase 3: weekly working hours, breaks, closures and special hours.
--
-- Times of day are stored as minutes after local midnight (0–1440) in the
-- business's own IANA time zone (businesses.timezone). They describe wall
-- clock times, so 09:00 stays 09:00 across daylight saving changes. The
-- availability engine converts them to absolute instants for each date.

-- One opening window per weekday (0 = Sunday … 6 = Saturday). A weekday
-- without a row is closed.
CREATE TABLE business_hours (
    business_id  BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    weekday      SMALLINT    NOT NULL,
    start_minute SMALLINT    NOT NULL,
    end_minute   SMALLINT    NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (business_id, weekday),
    CONSTRAINT business_hours_weekday_check CHECK (weekday BETWEEN 0 AND 6),
    CONSTRAINT business_hours_range_check   CHECK (start_minute >= 0 AND end_minute <= 1440
                                                AND start_minute < end_minute)
);

CREATE TRIGGER business_hours_set_updated_at
    BEFORE UPDATE ON business_hours
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Recurring breaks (e.g. lunch) on a weekday. They are removed from that
-- weekday's opening window; special hours replace them on specific dates.
CREATE TABLE business_breaks (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id  BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    weekday      SMALLINT    NOT NULL,
    start_minute SMALLINT    NOT NULL,
    end_minute   SMALLINT    NOT NULL,
    label        TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT business_breaks_weekday_check CHECK (weekday BETWEEN 0 AND 6),
    CONSTRAINT business_breaks_range_check   CHECK (start_minute >= 0 AND end_minute <= 1440
                                                 AND start_minute < end_minute),
    CONSTRAINT business_breaks_label_check   CHECK (length(label) <= 60)
);

CREATE INDEX business_breaks_business_idx ON business_breaks (business_id, weekday, start_minute);

CREATE TRIGGER business_breaks_set_updated_at
    BEFORE UPDATE ON business_breaks
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Dates on which the business takes no bookings (holidays, vacations).
-- Both dates are inclusive; ranges may overlap.
CREATE TABLE business_closures (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    start_date  DATE        NOT NULL,
    end_date    DATE        NOT NULL,
    reason      TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT business_closures_range_check  CHECK (end_date >= start_date AND end_date - start_date <= 366),
    CONSTRAINT business_closures_reason_check CHECK (length(reason) <= 200)
);

CREATE INDEX business_closures_business_idx ON business_closures (business_id, end_date);

CREATE TRIGGER business_closures_set_updated_at
    BEFORE UPDATE ON business_closures
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Opening windows for one specific date. When a date has any rows here,
-- they replace that weekday's regular hours and breaks.
CREATE TABLE business_special_hours (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id  BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE CASCADE,
    on_date      DATE        NOT NULL,
    start_minute SMALLINT    NOT NULL,
    end_minute   SMALLINT    NOT NULL,
    note         TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT business_special_hours_range_check CHECK (start_minute >= 0 AND end_minute <= 1440
                                                      AND start_minute < end_minute),
    CONSTRAINT business_special_hours_note_check  CHECK (length(note) <= 200)
);

CREATE INDEX business_special_hours_business_idx ON business_special_hours (business_id, on_date, start_minute);

CREATE TRIGGER business_special_hours_set_updated_at
    BEFORE UPDATE ON business_special_hours
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
