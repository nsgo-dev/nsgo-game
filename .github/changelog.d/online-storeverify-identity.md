### Added

- `online/storeverify`: added pure-Go `GooglePlayVerifier` (OAuth2 service-account RS256 token exchange with caching, Android Publisher v3 product and subscription verification, and Cloud Pub/Sub RTDN parsing and OIDC-authenticated webhook handler) and `SteamMicroTxnVerifier` (`ISteamMicroTxn` init, finalize, query, and verification with production/sandbox selection and error mapping) (#4415).
- `online/accounts/identity`: added built-in `GameCenter`, `PlayGames`, and `EOSConnect` `IdentityVerifier` implementations with strict `*.apple.com` SSRF guards, certificate and JWKS caching, audience validation, and asymmetric algorithm allowlists (#4415).
