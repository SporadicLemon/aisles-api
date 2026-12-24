# Privacy assessment: crowd-sourced shop layouts (Phase 2)

> **Status: draft for your review before trips go live.** This is a lightweight data
> protection impact assessment written alongside the code, to make the decisions visible. It
> is not legal advice. Check it, and the Tick Happens consent wording, before any phone uploads a
> trip. Then reread it whenever what is collected changes.

## What happens

Tick Happens (formerly Sortie) users who opt in let the app send, after a shop, the order in which they first ticked
each category of their list (for example produce, then bakery, then frozen) at the store they
chose. The Aisles server combines many such trips into a walking order per store, per chain
format and per chain, and serves those orders to every user of the app, opted in or not.

## What is collected

| Data | Why | Where |
| :--- | :--- | :--- |
| Store id (a public OpenStreetMap shop) | Which shop the order belongs to | `trip.store_id` |
| Category ids, in tick order (18 fixed ids such as `bakery`) | The order itself | `trip_step.category_id` |
| Seconds from the first tick to each category's first tick (0–7200) | Drops trips ticked at home; may later weight steps | `trip_step.seconds` |
| Upload time and its London date, set by the server | Ageing, retention, one trip per shop per day | `trip.created_at`, `trip.day` |
| App version string (≤ 40 characters) | Telling apart data from a buggy release | `trip.client_version` |
| SHA-256 of a random device token | Per-device caps and deletion on request | `device.token_hash`, `trip.device_hash` |

## What is not collected

- No item names, quantities, prices or list text: only the 18 category ids.
- No location. The store is one the user picked; the phone never sends its position, and
  the trip has no time from the phone.
- No account, name, email, advertising id or device identifier. The token is 32 random bytes
  made by the server; the server keeps only its hash, so a database leak can't be used to
  upload as, or delete for, any device.
- No IP address is stored. The API never logs request bodies, tokens or query strings, and
  deployments exclude Cloud Run's request log (Phase 1 plan, Task 9). Sentry receives
  errors, sampled traces and warning logs, with no bodies, tokens or query strings, and
  headers other than `User-Agent` and `X-Request-Id` removed.

## Lawful basis

Consent (UK GDPR Article 6(1)(a)): uploading is off until the user turns it on in the app,
and turning it off stops uploads. Whether a trip is personal data at all is arguable: it is
pseudonymous, low in detail and not linked to anyone. It is treated as personal data anyway,
because a device's trips over 90 days could show which shops someone uses and when.

## Retention and deletion

- Trips are deleted 90 days after upload by the nightly job. Tokens expire after 90 days and
  their device rows are deleted then; the phone registers again and gets a new, unlinked id.
- What remains is aggregate: published orders, each from at least 5 devices (stores) or 10
  (chains and formats), with a trip count and a confidence. No published order holds or
  reveals any one trip.
- `DELETE /v1/devices/me` deletes the device and all its trips at once (the app should call it
  when the user opts out). Trips sent under an earlier, expired token can no longer be tied to
  the phone; they are deleted when they reach 90 days.

## Recipients

No one receives trips. Processors: Google Cloud (Cloud Run in `europe-west2`, London) runs
the API and jobs; Neon (Postgres, AWS `eu-west-2`, London) stores the data; Sentry receives
scrubbed error reports. All trip data stays in the UK. Confirm each processor's terms at
deployment.

## Risks and mitigations

| Risk | Mitigation |
| :--- | :--- |
| Someone learns a person's regular shop from their trips | Trips are never served; only aggregates over ≥ 5 devices are. The database holds no name, account or location. Access to the database is limited to the deployment. |
| A database leak links trips together | Trips link only by a hashed random token that rotates every 90 days, and nothing older than 90 days exists. |
| Fake or malicious trips skew a shop's order | Registration limits per IP (held in memory per server instance, so a few instances allow a few times more), one trip per shop per day, 20 a day per device, each device's weight capped at 3 trips, robust pairwise ranking, publish thresholds, and a refit check weighted the same way. Not yet: Play Integrity or App Attest on registration. |
| The order shown is wrong and wastes people's time | Below the thresholds, the chain or national order is shown instead, and the app keeps learning on the phone too. |
| Tokens or bodies leak through logs | Never logged; tests check the logs for tokens and trip contents. |

## Before trips go live

1. Review this document and the app's opt-in wording (what is sent, why, how to stop).
   *Sortie's wording approved 18 December 2026 (Sortie plan `2026-12-15-store-directory-client.md`, Task 10).*
2. Create the nightly learn jobs' Cloud Scheduler triggers: they also enforce the 90-day
   deletion. *Staging: done (`aisles-learn-staging-nightly`, 02:30). Production: with go-live.*
3. Add the processing to the app's privacy notice. *Done 18 December 2026 (`https://sortie-4c40b.web.app/privacy`).*
4. Confirm the processors' terms. *Region decided: Neon `eu-west-2` (London), Cloud Run
   `europe-west2` (London). Google Cloud CDPA, Neon DPA and Sentry DPA confirmed 18 December 2026.*
5. *Decided: no Play Integrity or App Attest for launch.* Per-device caps, publish thresholds
   and registration limits are enough at small scale; add attestation if abuse appears.
