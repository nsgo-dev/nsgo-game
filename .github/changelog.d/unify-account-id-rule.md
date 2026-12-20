### Added

- `online/accounts/authtoken`: `ValidSubject` and `MaxSubjectBytes` define the account-ID rule every online service shares (#4184).

### Changed

- `online/accounts/authtoken`: `Signer.IssueFor` and `Verify` refuse a subject that `ValidSubject` refuses (#4184).
- `online/cloudsave`, `online/realtime`: account IDs longer than 128 bytes or holding control characters are refused (#4184).
- `online/economy`, `online/liveops/inbox`: account IDs holding C1 control characters are refused (#4184).
