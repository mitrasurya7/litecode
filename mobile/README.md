# LiteCode Mobile

Flutter Android companion app for **LiteCode**. Connects to a running LiteCode server over a remote URL (e.g., Tailscale Serve) using Bearer token pairing (`litecode -pair`).

## Prerequisites

- Flutter SDK (`dart` SDK `^3.13.1`)
- Android SDK / device or emulator

## Development

```bash
flutter pub get
flutter run
```

## Pairing with LiteCode Server

On the host running LiteCode:

```bash
litecode -pair -remote-url https://<host>.<tailnet>.ts.net
```

Scan the QR code from the LiteCode web UI (or enter the server URL and Bearer token manually) in the app.
