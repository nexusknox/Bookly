# TODO

## Known gaps

These are intentional deferrals. Each is scheduled for a later phase.

- [ ] **CSRF tokens** for all state-changing forms (Phase 9). For now, `SameSite=Lax` session
      cookies stop cross-site POSTs in modern browsers, but explicit tokens are still needed.
- [ ] **Rate limiting** on `/login` and `/register` (Phase 9).
- [ ] **Trusted proxy configuration.** `X-Real-IP` is trusted unconditionally. It is only used for
      logging and session metadata, never for authorization. Restrict it to requests from Nginx
      once rate limiting depends on it (Phase 9).
- [ ] **Welcome email** on registration (Phase 5).
- [ ] **Admin user management:** list, suspend and reactivate users (Phase 9). The schema and
      auth layer already enforce suspension.
- [x] Business profile creation for owners (Phase 2).
- [ ] **Admin business suspension UI** (Phase 9). Owners already cannot lift a suspension.
- [ ] **Orphaned upload files.** If deleting a file fails after its database row is removed, the
      file stays on disk (this is logged). A periodic sweep could remove unreferenced files.
- [ ] **Service deletion with appointments** (Phase 4). Appointments should keep a snapshot and
      reference services with `ON DELETE RESTRICT`. Once they exist, deleting a booked service
      should fail with a hint to deactivate it instead.
- [ ] **Gallery limit race.** The 12-image limit is checked before insert, so two simultaneous
      uploads could exceed it by one. This is harmless, but a row lock would make it exact.
- [ ] **Directory search scaling.** Substring search uses `ILIKE` and scans active businesses.
      Consider `pg_trgm` or full-text search with location, rating and service filters (Phase 8).
- [ ] **Image resizing/thumbnails.** Originals are served as uploaded (size-limited).
- [ ] Owner preview of an inactive business's public page.

## Possible improvements (not in the spec yet)

- [ ] Password reset by email
- [ ] Email address verification
- [ ] "Log out of all devices" (`SessionRepository.DeleteByUser` already exists)
- [ ] Sliding session renewal (sessions currently have a fixed absolute lifetime)
- [ ] Self-host Bootstrap instead of loading it from jsDelivr, to remove the CDN dependency

## Upcoming phases

- [x] **Phase 2:** business and service management, public business directory
- [ ] **Phase 3:** scheduling and availability engine (timezones, DST, concurrency-safe booking)
- [ ] **Phase 4:** appointment booking and status workflow
- [ ] **Phase 5:** email notifications and reminder worker
- [ ] **Phase 6:** reviews and ratings
- [ ] **Phase 7:** dashboards and analytics (Chart.js)
- [ ] **Phase 8:** search, filtering, pagination, UX polish
- [ ] **Phase 9:** administration and security hardening
- [ ] **Phase 10:** full test suite and production deployment (Nginx, systemd, TLS, backups)
