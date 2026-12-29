# Protocols

## Backend and widget

One JSON object per line. The backend exits on EOF, SIGINT or SIGTERM.

It sends three kinds of message:

- `snapshot`, after every change. `status` is `starting`, `setup` (no login yet), `connecting`, `ready`, `offline`,
  `unauthorized` (local password refused) or `keyring` (keyring not readable). The other fields only mean something when
  `status` is `ready`. A reading the purifier has not sent is `null`, and so is `speed` in auto mode. `manualSpeed` is
  the last speed somebody chose, or 0.
- `history`, at the start and every five minutes: `points` with `t` (Unix milliseconds), `v` (average PM2.5) and `pm10`
  (average PM10, missing if there was no reading).
- `result`, for every command: `id`, `ok`, and on failure an `error` of `invalid`, `offline` or `failed`. `ok` means
  that the purifier accepted the message. Its new state follows in a snapshot.

Commands have a string `id` and an `op`:

| Operation | Field | Effect |
| --- | --- | --- |
| `refresh` | – | Request everything, or reconnect now if offline |
| `setPower` | `on` | |
| `setSpeed` | `speed`: 1–10 | Also turns the fan on and leaves auto |
| `setAuto` | `on` | Off returns to the last manual speed, or 4 if none is known |
| `setNight` | `on` | |

## Backend and purifier

Source: [measurements on an HJ10](https://github.com/jrmy-dev/smartthings-edge-drivers/blob/main/docs/protocols/dyson-hj10.md)
with firmware `0897PF.00.01.004.0007`, by jrmy-dev.

- MQTT 3.1.1 over plain TCP, port 1883. The user name is the serial number.
- Client IDs may have at most 23 characters. Every connection uses a new one.
- Wildcard subscriptions are refused, so `897/<serial>/status/current` and `/status/faults` are subscribed by name.
  Commands go to `897/<serial>/command`.
- State changes are pushed as `[previous, current]` pairs. Sensor data is never pushed, so the backend requests it every
  minute, and the full state every five.
- 150 seconds of silence count as a lost connection. Retries back off from 5 to 60 seconds. Waking from sleep reconnects
  at once.

Those notes found no mDNS service. The unit this plugin was developed with does answer for `<serial>.local`. Replies are
only sent to the multicast group if the question comes from port 5353, and Omarchy's firewall blocks any other kind, so
the backend asks as a full mDNS client.
