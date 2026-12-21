# Agent Note: Accounts identity verifier boundary

Status: implemented

## Problem

The accounts service accepted provider callbacks but supplied no safe verifier for signed OIDC or Apple identity tokens. Steam and mini-program exchanges also need each game's private credentials and provider SDK contract.

## Decision

`accounts/identity` verifies OIDC and Apple JWTs with issuer, audience, time and JWKS signature checks. It wraps Steam and mini-program server-side exchange callbacks and redacts callback errors before they reach callers. Built-in verifiers for Apple Game Center, Google Play Games Services, and EOS Connect were added in [storeverify and identity verifiers](../feature/2026-12-21-storeverify-identity-verifiers-4415.md) (#4415).

## Alternatives considered

- Keep every provider as an application callback. That leaves JWT signature and claim validation duplicated in each service, so OIDC and Apple receive a shared verifier.
- Use a third-party JWT library. Verification stays explicit and small in the standard library: three signature algorithms, issuer, audience, time and key-set checks, which #2123's first verifier and #2240's were merged into.
- Add provider SDK credentials to the accounts YAML. Secrets and provider-specific exchange contracts differ per deployment, so callbacks remain the boundary for Steam and mini-programs.

## Consequences

Services can verify OIDC and Apple tokens without sharing provider code, while provider exchange credentials stay outside project files. The JWKS cache lasts an hour, and an unknown key ID refreshes it at most once every five minutes, so a token with an invented key ID cannot make the service fetch the key set on every request. JWKS entries are decoded member by member, so arrays such as `x5c` do not hide a key. Refusals wrap `ErrInvalidToken`; a nonce is not checked. Game Center, Play Games, and EOS Connect built-in verifiers are documented in [storeverify and identity verifiers](../feature/2026-12-21-storeverify-identity-verifiers-4415.md).
