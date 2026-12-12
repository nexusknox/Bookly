-- Phase 3: appointments and the constraint that prevents double booking.
--
-- A business serves one appointment at a time. Each appointment occupies
-- [blocked_from, blocked_until): its own time plus the service's
-- preparation (before) and clean-up (after) buffers. No two pending or
-- confirmed appointments of the same business may occupy overlapping time.
--
-- The service name, price, currency, duration and buffers are copied when
-- the appointment is made, so later edits to the service do not change
-- historical appointments.

-- appointment_block_box maps an appointment's occupied time to a flat box
-- (x = seconds since the Unix epoch, y = business ID) so that a GiST
-- exclusion constraint on && rejects overlaps within one business. Boxes are
-- closed, so the end is pulled in by 1 ms to keep back-to-back appointments
-- legal. This uses only built-in operator classes, so no extension (such as
-- btree_gist) is required. timestamptz - timestamptz and extract(epoch FROM
-- interval) are immutable, as an index expression must be.
CREATE FUNCTION appointment_block_box(business_id BIGINT, from_ts TIMESTAMPTZ, until_ts TIMESTAMPTZ)
RETURNS box
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT box(
        point(extract(epoch FROM from_ts - to_timestamp(0))::float8, business_id::float8),
        point(extract(epoch FROM until_ts - to_timestamp(0))::float8 - 0.001, business_id::float8))
$$;

CREATE TABLE appointments (
    id                    BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    business_id           BIGINT      NOT NULL REFERENCES businesses (id) ON DELETE RESTRICT,
    service_id            BIGINT      NOT NULL REFERENCES services (id) ON DELETE RESTRICT,
    customer_id           BIGINT      NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    service_name          TEXT        NOT NULL,
    price_cents           BIGINT      NOT NULL,
    currency              TEXT        NOT NULL,
    duration_minutes      INTEGER     NOT NULL,
    buffer_before_minutes INTEGER     NOT NULL DEFAULT 0,
    buffer_after_minutes  INTEGER     NOT NULL DEFAULT 0,
    starts_at             TIMESTAMPTZ NOT NULL,
    ends_at               TIMESTAMPTZ NOT NULL,
    blocked_from          TIMESTAMPTZ NOT NULL,
    blocked_until         TIMESTAMPTZ NOT NULL,
    status                TEXT        NOT NULL DEFAULT 'pending',
    customer_notes        TEXT        NOT NULL DEFAULT '',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT appointments_status_check   CHECK (status IN ('pending', 'confirmed', 'rejected',
                                                            'cancelled', 'completed', 'no_show')),
    CONSTRAINT appointments_time_check     CHECK (ends_at > starts_at
                                              AND blocked_from <= starts_at
                                              AND blocked_until >= ends_at),
    CONSTRAINT appointments_snapshot_check CHECK (length(service_name) BETWEEN 1 AND 120
                                              AND price_cents >= 0
                                              AND currency ~ '^[A-Z]{3}$'
                                              AND duration_minutes > 0
                                              AND buffer_before_minutes >= 0
                                              AND buffer_after_minutes >= 0),
    CONSTRAINT appointments_notes_check    CHECK (length(customer_notes) <= 1000),

    CONSTRAINT appointments_no_overlap EXCLUDE USING gist (
        appointment_block_box(business_id, blocked_from, blocked_until) WITH &&
    ) WHERE (status IN ('pending', 'confirmed'))
);

-- Availability lookups: the active appointments of a business in a window.
CREATE INDEX appointments_business_blocked_idx ON appointments (business_id, blocked_from)
    WHERE status IN ('pending', 'confirmed');
CREATE INDEX appointments_business_starts_idx ON appointments (business_id, starts_at);
CREATE INDEX appointments_customer_starts_idx ON appointments (customer_id, starts_at);
CREATE INDEX appointments_service_idx ON appointments (service_id);

CREATE TRIGGER appointments_set_updated_at
    BEFORE UPDATE ON appointments
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
