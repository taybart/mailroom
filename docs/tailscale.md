# A second tailnet, alongside the first

The Tailscale Mac app is only on one tailnet at a time. To reach a second one
(say, work) without switching, run a second `tailscaled` in **userspace
mode**. It doesn't create a network interface or touch routes or DNS, so it
can't fight with the app. All it does is open a SOCKS5 proxy on localhost
that leads into the other tailnet. Mailroom's `proxy` rules then send just
those hosts through it (see [Proxying hosts](../README.md#proxying-hosts)).

Everything below runs as your user. No `sudo`.

## 1. Install the open-source daemon

The Mac app doesn't ship a standalone `tailscaled`, but Homebrew does:

```sh
brew install tailscale
```

This gives you `/opt/homebrew/bin/tailscaled` and `tailscale`. **Don't** run
`brew services start tailscale`. That starts a root daemon with a real
network interface, which is the thing that conflicts with the app.

## 2. Pick a state directory

The second node needs its own state, so it gets its own identity and login:

```sh
mkdir -p ~/.local/share/tailscale-work
```

## 3. The LaunchAgent

Save this as `~/Library/LaunchAgents/local.tailscaled-work.plist`. launchd
doesn't expand `~` or `$HOME`, so change `/Users/you` to your real home
directory everywhere.

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>local.tailscaled-work</string>
  <key>ProgramArguments</key>
  <array>
    <string>/opt/homebrew/bin/tailscaled</string>
    <string>--tun=userspace-networking</string>
    <string>--statedir=/Users/you/.local/share/tailscale-work</string>
    <string>--socket=/Users/you/.local/share/tailscale-work/tailscaled.sock</string>
    <string>--port=41642</string>
    <string>--socks5-server=localhost:1055</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardErrorPath</key><string>/Users/you/.local/share/tailscale-work/tailscaled.log</string>
</dict>
</plist>
```

| flag | why |
|------|-----|
| `--tun=userspace-networking` | No interface, routes or DNS changes. This is what lets it run next to the app. |
| `--statedir` | Its own keys and login, separate from the app's. |
| `--socket` | Its own control socket. Without it, the `tailscale` CLI would talk to the wrong daemon. |
| `--port=41642` | A fixed WireGuard UDP port that isn't 41641, the port the app uses. |
| `--socks5-server` | The proxy that browsers (and Mailroom's PAC) send traffic to. |

If you also want an HTTP proxy, for tools that can't do SOCKS, add
`--outbound-http-proxy-listen=localhost:1056`.

Load it:

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.tailscaled-work.plist
```

## 4. Log in to the second tailnet

The CLI needs `--socket` every time, so an alias saves typing:

```sh
alias tsw='tailscale --socket=$HOME/.local/share/tailscale-work/tailscaled.sock'

tsw up --hostname=my-mac-work --accept-routes
```

`up` prints a login URL. Open it in a browser where you're signed in to the
**work** identity. Once that's done:

```sh
tsw status
```

lists the work tailnet's machines, while the app stays on your personal one.

- `--accept-routes` is only needed if the work tailnet uses subnet routers
  (hosts that resolve to `10.x` and similar private addresses). It doesn't
  change anything on your Mac. In userspace mode, those routes only apply to
  traffic that goes through the proxy.
- MagicDNS works through the proxy as long as the client lets the proxy
  resolve names: `socks5h://` in curl, and `socks5://` in Mailroom's `proxy`
  (Mailroom's PAC handles this).

## 5. Check the proxy

```sh
curl -sS --proxy socks5h://localhost:1055 http://some-host.your-tailnet.ts.net
```

If that works, the daemon is fine, and anything left to fix is on the
browser or Mailroom side.

## 6. Point Mailroom at it

```toml
[[rule]]
name = "Work tailnet"
match = ["*.your-tailnet.ts.net", "*.internal.workco.com"]
proxy = "socks5://127.0.0.1:1055"
```

Then tick **Use as System Proxy** in the Mailroom menu. Details and caveats
are in [Proxying hosts](../README.md#proxying-hosts).

## 7. Private DNS zones (split DNS)

If the work tailnet pushes split DNS (DNS settings in the admin console,
such as a Route 53 private zone reached through a subnet router), names in
those zones won't resolve through the proxy on their own:

```
socks5: client connection failed: lookup svc.corp.local: i/o timeout
```

In userspace mode the daemon doesn't install DNS on the Mac
(`dns: using dns.noopManager` in its log). Its SOCKS5 server resolves names
that aren't MagicDNS with macOS's resolver, which knows nothing about the
work tailnet's routes. That resolver sends other names to your *personal*
tailnet's 100.100.100.100, and `.local` names to multicast DNS. The daemon's
own resolver does know the routes:

```sh
tsw dns query svc.corp.local      # answers fine
```

Names in public DNS that point at private addresses (`*.rds.amazonaws.com`,
for example) aren't affected, because any resolver can answer them.

The fix is to add a `resolver` to the Mailroom rule, so Mailroom resolves
these names with the daemon's resolver before proxying them:

```toml
[[rule]]
name = "Work tailnet"
match = ["*.your-tailnet.ts.net", "corp.local"]
proxy = "socks5://127.0.0.1:1055"
resolver = "tailscale:~/.local/share/tailscale-work/tailscaled.sock"
```

Check it with `mailroom resolve svc.corp.local`. See
[Split DNS and private zones](../README.md#split-dns-and-private-zones) for
how it works.

## Day to day

```sh
launchctl kickstart -k gui/$(id -u)/local.tailscaled-work   # restart
launchctl bootout gui/$(id -u)/local.tailscaled-work         # stop and unload
tail -f ~/.local/share/tailscale-work/tailscaled.log         # logs
tsw status                                                   # peers
```

- **After `brew upgrade tailscale`**, restart the agent. Until you do,
  `tsw` warns `client version … != tailscaled server version …` because
  the old daemon is still running.
- **`tsw` hangs or says it can't connect**: the daemon isn't running. Check
  `launchctl print gui/$(id -u)/local.tailscaled-work` for the last exit code,
  and look at the log.
- **Login expired**: run `tsw up` again. Your work tailnet's key expiry
  applies to this node just like any other.
- **Two machines with the same name** in the work admin console: give each
  one its own `--hostname`.
