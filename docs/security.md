# Security

DisplayLab controls a display and stores measurements. It needs no cloud account and no domain. This document describes what it protects, how, and what it does not protect against.

## Threat model

**Protected against:**

- Web pages in any browser on the computer or the network that try to call DisplayLab: cross-site requests, CSRF, cross-site WebSocket hijacking and DNS rebinding.
- Other devices on the local network that have not been paired.
- A paired phone that is lost or no longer trusted: its access can be removed at once.
- Passive eavesdropping and tampering on the LAN, in the two encrypted transport modes.

**Out of scope:**

- Other users or malware on the same computer. Anyone who can read the data directory or the terminal output can act as the administrator.
- An attacker on the LAN when you have chosen the unencrypted HTTP mode. That mode is explicitly insecure.
- Physical access to an unlocked paired phone.

## Listeners

DisplayLab always listens on `127.0.0.1` (default port 8710) for the desktop UI. A second listener for phones exists only while **Phone access** is on. It binds to one private address that you choose (RFC 1918, IPv6 ULA; never `0.0.0.0` and never a public address), defaults to port 8711, and turns itself off after a period without authenticated use: 30 minutes by default, configurable from 5 minutes to 24 hours. Phone access is always off when DisplayLab starts.

## Authentication

**Administrator (the computer).** At start-up DisplayLab prints a sign-in link with a random 256-bit token in the URL fragment. The fragment is never sent in HTTP requests or written to logs, and the UI removes it from the address bar and history. The token can only be redeemed on the loopback listener. Redeeming it creates a session cookie `dl_admin` (`HttpOnly`, `SameSite=Strict`, 12 hours), which is honoured only on the loopback listener. Sessions live in memory and end when DisplayLab stops; the next start prints a new link.

**Phones.** On the desktop you create a pairing code: 256 bits, single use, valid for 2 minutes, shown as a QR code with the code in the URL fragment. The phone redeems it over the LAN listener only and receives its own device token in the cookie `dl_device` (`HttpOnly`, `SameSite=Strict`, `Secure` over HTTPS). The database stores only the token's SHA-256 hash, the device name and timestamps. Device names are limited to 60 characters and may not contain control or format characters, such as bidi overrides, that could disguise one device as another. Device cookies are honoured only on the LAN listener.

**Removal.** Removing a phone on the desktop revokes its token in the database. This cannot be undone. The phone's open WebSocket connections stop receiving events at once and are closed within a second, even if the phone does not answer. A connection opened at the same moment as the revocation is checked again after it is registered, so it cannot slip through. Revoked devices are kept in the database for the record, but the UI no longer lists them. Signing out on the computer closes the computer's connections the same way.

**Permissions.** Phones can view sessions, start, pause, resume and stop sweeps, and create new ones. Only the desktop can change phone access, create pairing codes and remove devices, and only the desktop receives events about these.

**Rate limits.** Sign-in attempts are limited per client address and globally. Pairing attempts are limited per client address only: codes are 256-bit and expire within minutes, so a global limit would only let one device on the network block everyone else's pairing. Both use a token bucket with 5 attempts at once and 10 per minute.

## Browser-side protections

- **DNS rebinding.** Every request's `Host` header must name the listener itself: `127.0.0.1`, `localhost` or `[::1]` with the loopback port, or the LAN address or certificate names with the LAN port. Anything else is refused with `421 Misdirected Request` before routing.
- **Cross-site requests.** `http.CrossOriginProtection` (Fetch metadata and `Origin`) rejects cross-origin state-changing requests. Every state-changing request also needs an `X-CSRF-Token` header, which is per session for the administrator and per device for phones. It is compared in constant time.
- **WebSocket.** The `Origin` must match the listener's host, and the same authentication applies as for REST.
- **Requests.** JSON bodies are limited to 64 KiB, must be exactly one JSON object (not `null`, an array or a bare value) and may not contain unknown fields.
- **Response headers.** A strict Content-Security-Policy (`default-src 'self'`; no inline scripts or styles; `frame-ancestors 'none'`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy` and `Cross-Origin-Resource-Policy: same-origin`, a restrictive `Permissions-Policy`, and `Cache-Control: no-store` for the API.

## Transport modes for phones

| Mode | Protection | Setup |
|---|---|---|
| **Encrypted with a local certificate** (recommended) | TLS 1.2 or later | DisplayLab creates a certificate authority (ECDSA P-256, valid for 5 years) and issues server certificates valid for 397 days, never beyond the CA's own expiry. The CA is **name-constrained**: it can only issue for the private IPv4 ranges (RFC 1918), IPv6 unique local addresses and the `.local`, `.lan`, `.home.arpa` and `.internal` domains, so trusting it cannot compromise public websites. The CA is kept until it expires. It is never replaced silently: if one of its files is missing or unreadable, DisplayLab reports an error instead of creating a new CA that every phone would have to install again. |
| **Encrypted with your own certificate** | TLS with a certificate you provide (for example from ACME DNS-01 for a domain you control) | Give the PEM certificate and key files. Every name the certificate is valid for is accepted as a host, wildcards included. For a wildcard-only certificate, also give the name phones should use. That name must resolve to this computer on your network. |
| **Unencrypted HTTP** | None | You must confirm the risk (`acknowledgeInsecure`). The UI shows a warning on both the computer and the phone for as long as it is in use. Browsers also disable secure-context features in this mode, such as keeping the screen on. |

**Installing the local CA on an iPhone.** The pairing panel shows a second QR code for the certificate and its SHA-256 fingerprint. Safari warns once that the connection is not private, because the CA is not trusted yet. Download the profile, install it under Settings → General → VPN & Device Management, and enable full trust under Settings → General → About → Certificate Trust Settings. Before trusting it, compare the fingerprint on the phone with the one on the computer. This check is what protects the first download.

## Data at rest

The data directory is created with mode `0700`, and the CA key with mode `0600`. The SQLite database holds sessions, measurements and the hashes of device tokens, never tokens in plain text. A lock file prevents two DisplayLab processes from using the same data directory.

## Pattern generator safety

The generator receives heartbeats during a session. Without a heartbeat it shows a dark idle screen within its watchdog timeout (at most 10 s), so a bright full-field pattern is not left on an OLED panel if DisplayLab stops. When a session ends for any reason, the generator returns to idle. A measurement session never changes the TV's own settings.

## Reporting a vulnerability

Please report security problems privately through GitHub's [private vulnerability reporting](https://github.com/Media-manager52/DisplayLab/security/advisories/new) rather than in a public issue.
