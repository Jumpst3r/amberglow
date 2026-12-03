-- Before shared collections stopped seeding Read Later, accepting a share
-- inserted every paper into the recipient's per-user shelf. Those rows have no
-- provenance, so they cannot be distinguished from an explicit toggle after
-- the fact. Clear the legacy set once; future explicit toggles continue to be
-- stored in shared_read_later normally.
DELETE FROM shared_read_later;
