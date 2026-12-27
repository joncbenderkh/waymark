# waymark

waymark keeps DNS records pointed at a host's current address. A systemd timer
starts it every five minutes; it compares each configured record with the live
one at the DNS provider, updates it if they differ, and exits.

- The address comes from a network interface (LAN addresses are fine) or, behind
  NAT, from an external service.
- It keeps no state, so a failed update is tried again on the next run.
- It refuses to update a zone that the provider no longer serves.
- Any failure makes the run, and so the systemd unit, fail.

It manages A records at Cloudflare.

## Install

You need Linux with systemd 254 or later, and Go 1.26 or later to build from source.

### 1. Install the files

From a checkout of this repository:

```sh
CGO_ENABLED=0 go build -trimpath -o waymark .
sudo install -m 0755 waymark /usr/local/bin/waymark
sudo install -m 0644 systemd/waymark.service systemd/waymark.timer /etc/systemd/system/
sudo systemctl daemon-reload
```

To update waymark later, repeat this step.

### 2. Write the config

Start from the example. This replaces an existing config, so do it only once:

```sh
sudo install -D -m 0644 config.example.toml /etc/waymark/config.toml
```

Then edit `/etc/waymark/config.toml`; its comments explain the settings. The
service runs as a temporary user, so the file must stay readable by everyone. It
holds no secrets.

### 3. Create a Cloudflare API token

In the Cloudflare dashboard, create a custom API token that can do no more than
waymark needs:

| Setting | Value |
|---|---|
| Permissions | Zone / Zone / Read |
| | Zone / DNS / Edit |
| Zone resources | Include / Specific zone / your zone |

### 4. Store the token

Store it encrypted, so that only this machine can read it:

```sh
sudo install -d -m 0700 /etc/credstore.encrypted
sudo sh -c 'token=$(systemd-ask-password "Cloudflare API token:") &&
  printf %s "$token" |
  systemd-creds encrypt --name=cloudflare-api-token - /etc/credstore.encrypted/cloudflare-api-token'
```

A plain file, `/etc/credstore/cloudflare-api-token`, works too. Make it readable
by root only, and do not keep both: the plain file wins.

### 5. Try it

This logs what waymark would change, without changing it. It runs a copy of the
service with `--dry-run` added, which is gone after the next reboot:

```sh
sed 's|^ExecStart=.*|& --dry-run|' /etc/systemd/system/waymark.service |
  sudo tee /run/systemd/system/waymark-dry-run.service >/dev/null
sudo systemctl daemon-reload
sudo systemctl start waymark-dry-run.service
journalctl -u waymark-dry-run.service
```

### 6. Start the timer

```sh
sudo systemctl enable --now waymark.timer
```

## Check on it

```sh
systemctl list-timers waymark.timer   # last and next run
systemctl status waymark.service      # result of the last run
journalctl -u waymark.service         # log
```

To run it now, use `sudo systemctl start waymark.service`. To change how often it
runs, use `sudo systemctl edit waymark.timer`; an empty `OnUnitActiveSec=` line
before the new value replaces the default instead of adding to it, but it also
clears `OnBootSec=`, so set both.

## Uninstall

```sh
sudo systemctl disable --now waymark.timer
sudo systemctl stop waymark.service
sudo systemctl reset-failed waymark.service   # "not loaded" is fine
sudo rm /etc/systemd/system/waymark.service /etc/systemd/system/waymark.timer
sudo rm -rf /etc/systemd/system/waymark.service.d /etc/systemd/system/waymark.timer.d
sudo rm -r /usr/local/bin/waymark /etc/waymark
sudo rm -f /etc/credstore.encrypted/cloudflare-api-token /etc/credstore/cloudflare-api-token
sudo systemctl daemon-reload
```

Delete the API token in the Cloudflare dashboard as well.

## License

[GPL-3.0-only](LICENSE)
