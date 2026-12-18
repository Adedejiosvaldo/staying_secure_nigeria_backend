# SafeTrace (Staying Secure Nigeria): backend

SafeTrace helps people travelling on Nigerian roads. Version 1 is **Trip Mode only**:

1. A traveller sets up a trip: destination, arrival time, 1 to 3 trusted contacts, and what they know about the vehicle (plate, driver's number, transport company, park, their own phone's IMEI).
2. The phone reports its location every few minutes. The server keeps only the last few reports.
3. A watchdog checks every running trip once a minute. If the phone goes quiet, it climbs an alert ladder that depends on risk.
4. When the trip ends, the trip is deleted. Only anonymous counters remain (how many notes and alerts went out, and whether the traveller called it a false alarm), so the test can be judged against its stop rules.

Trip plans are visible only to the traveller's own app (with its device token) and, by text message, to the contacts they chose. There is no endpoint that lists or searches trips or users.

## The alert ladder

| Situation | What happens |
|---|---|
| Phone quiet 10 min, **after dark (18:30 to 06:00 Lagos) on a known risky road or one the traveller flagged** | Full alert (incident pack) to contacts |
| Phone quiet 30 min | Text to the traveller: open the app and tap I'm OK |
| Phone quiet 45 min | Soft note to contacts: "probably the battery" if it was at 15% or less, otherwise "signal often drops", no action needed yet |
| Phone quiet 60 min | Full alert to contacts |
| 45 min past arrival time, phone still reporting | Text to the traveller |
| 60 min past arrival time, phone still reporting | Soft note to contacts: still reporting, probably delayed. Lateness alone never sends the full alert |
| Phone reports again after contacts were told | "Back in touch" to contacts |
| Traveller taps I'm OK | Ladder resets; if they're late, arrival time moves on by an hour; contacts hear "says they're OK" if they had been told |
| Trip ends after any note | Contacts hear it ended |
| Trip left running 12 h past arrival (72 h after a full alert) | Closed and deleted |

The incident pack is 3 or 4 short texts: last position with a map link and battery, up to 3 earlier positions, vehicle details and the traveller's number and IMEI, and a first-hour guide (call them, call 112 with the plate and location, call the transport company, record every ransom call and ask for the family code word). The code word itself never leaves the phone.

The built-in risky-road list (`internal/tripmode/corridors.json`) is a **rough starter list** with approximate town positions and a 15 km buffer. Review it before the test, or point `CORRIDORS_FILE` at your own.

All timings are in `tripmode.DefaultLadder()`.

## API (all under `/v1`, JSON)

| Method and path | Auth | Purpose |
|---|---|---|
| `POST /devices` | invite code | Register a phone: `{"name","phone","invite_code"}` returns `{"device_id","token"}`. The token is shown once; only its hash is stored |
| `DELETE /devices/me` | token | Delete this phone and any running trip |
| `POST /trips` | token | Start a trip: `{"destination","eta","contacts":[{"name","phone"}],"details":{"plate","driver_phone","company","park","imei"},"risky_route","fix":{...}}` |
| `GET /trips/active` | token | The running trip, or 404 |
| `POST /trips/:id/ping` | token | Location report: `{"lat","lng","accuracy_m","battery_pct","at"}`. Answers with the trip, including `if_silent`: what happens and when if the phone goes quiet now |
| `POST /trips/:id/ok` | token | I'm OK: `{"extend_minutes"}` optional |
| `POST /trips/:id/end` | token | End and delete: `{"reason":"arrived"|"cancelled","false_alarm","alerts_made_sense"}` |
| `GET /health` | none | Liveness |

Auth is `Authorization: Bearer <token>`. A trip ID that belongs to another phone answers 404.

## Text messages

`SMS_PROVIDER` picks how texts go out:

- `log` (default): printed to the server log, nothing sent. Use for development and the Tecno battery test.
- `smsgate` (easiest for the January test): a spare Android phone with a Nigerian SIM runs the open-source [SMS Gateway for Android](https://sms-gate.app/) app, and texts go out from that SIM like normal texts. No sender ID registration or company documents. Set `SMSGATE_USER` and `SMSGATE_PASSWORD` from the app's Cloud server screen; `SMSGATE_URL` defaults to the public relay. Keep that phone charged, on Wi-Fi or data, and with SMS credit. In cloud mode the texts pass through the app's relay.
- `twilio`: the existing Twilio account. Set `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN` and `SMS_FROM`. Nigeria needs a pre-registered alphanumeric sender ID for reliable delivery (Twilio says about 3 weeks), and numeric international senders fail on MTN, Airtel and 9mobile.
- `termii`: Termii, once there is an account and an approved sender ID. Set `TERMII_API_KEY` and `SMS_FROM`. `TERMII_BASE_URL` is the API address in the Termii dashboard. `TERMII_CHANNEL=dnd` reaches numbers on the Do-Not-Disturb list.

`SMS_FALLBACK` names a second provider to try when the first fails, for example `SMS_PROVIDER=smsgate` with `SMS_FALLBACK=twilio`.

Each text is tried three times. Sending never holds up the app or the watchdog.

## Run it

```bash
cp .env.example .env          # set DATABASE_URL, INVITE_CODE
docker compose up -d postgres # or any Postgres 13+
go run ./cmd/api              # creates its tables on start
go test ./...
```

The server creates its own tables (`tm_devices`, `tm_trips`, `tm_trip_outcomes`) on start; no migration step is needed for Version 1.

## Not in Version 1

Commute check-ins, quiet location reporting after a phone is taken, anything for mass raids, the earlier blackbox upload, user search, timers and incident reports. Their code is still in `internal/services` and `internal/handlers` but the server does not register it. The earlier README is in `docs/legacy-README.md`.

## Licence

Apache License 2.0. See `LICENSE`.
