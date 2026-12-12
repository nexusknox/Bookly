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
- [x] **Service deletion with appointments.** Appointments keep a snapshot and reference
      services with `ON DELETE RESTRICT`. Deleting a booked service fails with a hint to
      deactivate it instead (done in Phase 3).
- [ ] **Gallery limit race.** The 12-image limit is checked before insert, so two simultaneous
      uploads could exceed it by one. This is harmless, but a row lock would make it exact.
- [ ] **Directory search scaling.** Substring search uses `ILIKE` and scans active businesses.
      Consider `pg_trgm` or full-text search with location, rating and service filters (Phase 8).
- [ ] **Image resizing/thumbnails.** Originals are served as uploaded (size-limited).
- [ ] Owner preview of an inactive business's public page.

## Scheduling limitations (Phase 3)

- [ ] **One appointment at a time per business.** There is no staff or resource model, so a
      business cannot serve two customers at once. Adding staff would mean scoping the exclusion
      constraint and the availability engine per staff member.
- [ ] **No overnight hours.** A working window ends at midnight at the latest. A business open
      22:00–02:00 needs two windows on consecutive days, and an appointment cannot cross
      midnight.
- [ ] **Customer booking UI** (Phase 4). `AvailabilityService.Reserve` and the
      concurrency-safe insert exist and are tested, but no HTTP route creates appointments yet.
      The public availability page lists free times without booking links.
- [ ] **Repeated hour on fall-back days.** When clocks go back, the repeated hour's start times
      are offered only once, at their first occurrence.
- [ ] **Stale breaks.** Breaks are checked against the opening hours when they are added. If
      the hours change later, a break outside them is harmless (it is simply ignored), but it is
      not flagged.
- [ ] **Time zone changes.** Changing a business's time zone keeps its hours as wall-clock
      times in the new zone. Existing appointments keep their absolute times. Owners are not
      warned about appointments that fall outside the new hours.
- [ ] **Changing hours with existing bookings.** Changing hours, closures or rules does not
      affect existing appointments; there is no warning about appointments that now fall outside
      availability (Phase 4 owner tools).
- [ ] **Old closures and special hours** are hidden once they pass but never deleted. A
      periodic cleanup job could purge them.
- [ ] **Slot grid anchor.** Start times are spaced from the start of each working window. A
      preparation buffer therefore pushes the first slot to the next grid point (e.g. 09:15
      rather than 09:05 with 15-minute slots and 5 minutes of preparation).

## Possible improvements (not in the spec yet)

- [ ] Password reset by email
- [ ] Email address verification
- [ ] "Log out of all devices" (`SessionRepository.DeleteByUser` already exists)
- [ ] Sliding session renewal (sessions currently have a fixed absolute lifetime)
- [ ] Self-host Bootstrap instead of loading it from jsDelivr, to remove the CDN dependency

## Upcoming phases

- [x] **Phase 2:** business and service management, public business directory
- [x] **Phase 3:** scheduling and availability engine (timezones, DST, concurrency-safe booking)
- [ ] **Phase 4:** appointment booking and status workflow (waiting for approval)
- [ ] **Phase 5:** email notifications and reminder worker
- [ ] **Phase 6:** reviews and ratings
- [ ] **Phase 7:** dashboards and analytics (Chart.js)
- [ ] **Phase 8:** search, filtering, pagination, UX polish
- [ ] **Phase 9:** administration and security hardening
- [ ] **Phase 10:** full test suite and production deployment (Nginx, systemd, TLS, backups)
