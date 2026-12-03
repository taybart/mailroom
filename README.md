# Mailroom

Mailroom pretends to be your default browser. Every link you click outside a
browser (Slack, Mail, Calendar, the terminal) goes to Mailroom, which sends it
to a native app when a rule matches, or on to your real browser.

## Install (macOS)

```sh
make install
```

Then click the envelope in the menubar → **Default Browser** and confirm.

On Linux, `mailroom install` registers a `.desktop` file and makes it the
default browser. Each click runs `mailroom open <url>`.

## Config

The config lives at `$XDG_CONFIG_HOME/mailroom/config.toml` (usually
`~/.config/mailroom/config.toml`). Get to it with **Edit Config…** in the menu,
or run `mailroom config` to print the path. Mailroom reads it again on every
link, so changes apply right away. If the file has an error, every link goes
to your browser and the menu shows the error.

To check where a URL would go without opening it:

```sh
~/Applications/Mailroom.app/Contents/MacOS/mailroom test 'https://acme.zoom.us/j/123'
```

### `browser`

Your actual browser: it gets every link that no rule claims. Defaults to Safari
on macOS, `firefox` on Linux and `msedge` on Windows.

```toml
browser = "Firefox"              # app name
browser = "com.google.Chrome"    # or bundle id
browser = "/Applications/Zen.app" # or path
```

A value with two or more dots and no spaces is treated as a bundle id;
anything else goes to `open -a`. To find an app's bundle id:
`osascript -e 'id of app "Arc"'`. On Linux this is a command
(`firefox`, `/usr/bin/chromium`).

Don't set this to Mailroom itself.

### `browser_args`

Launch arguments for `browser`, most often to pick a profile:

```toml
browser = "com.vivaldi.Vivaldi"
browser_args = ["--profile-directory=Profile 1"]
```

Chromium-based browsers (Chrome, Vivaldi, Brave, Arc, Edge) take
`--profile-directory=<dir>`. The folder name is not the profile's display
name: open `vivaldi://about` (or `chrome://version`) in that profile and look
at the last part of **Profile Path**. It's usually `Default` or `Profile N`.
Firefox uses `["-P", "profile name"]`.

On macOS, launching with arguments runs `open -n`. Chromium browsers pass that
to the window you already have open. Apps that don't do this will start a second
copy of themselves, so use arguments only with browsers.

### `include`

Pulls in rules and settings from other files. This lets you keep basic rules
in public dotfiles and work-only rules in a private file:

```toml
include = ["private.toml", "conf.d/*.toml", "~/work/mailroom.toml"]
```

- Relative paths resolve against the file that includes them. `~/` means
  your home directory, and globs are allowed.
- **A file that doesn't exist is skipped**, so the same public config works on
  machines without the private file. To catch a typo in a file name, look at
  **Config Files** in the menu (✓ loaded, ✗ not found). The log also gets a
  `config: loaded …; missing …` line whenever that changes, and
  `mailroom test <url>` prints `from:` and `missing:` lines.
- Relative paths resolve from where the including file **is**, not from where
  it links to. So if `config.toml` is a symlink into your dotfiles,
  `private.toml` means `~/.config/mailroom/private.toml`.
- Included files override the file that includes them. Their rules are
  checked **first** (in include order), and a `browser` or `browser_args` they
  set wins.
- Included files can include other files. A file that ends up including itself
  is an error.
- Each file is parsed separately, so an error names the file it's in.

### `[[rule]]`

Rules are checked from top to bottom, and the first match wins. Each rule needs
at least one matcher (`match` or `regex`) and at least one action (`app` or
`rewrite`).

| key       | type             | meaning |
|-----------|------------------|---------|
| `name`    | string           | Label shown in the menu and log. Optional. |
| `match`   | array of strings | Glob patterns matched against `host/path`. The query string is ignored. |
| `regex`   | string           | Go regexp matched against the full URL. If `match` is set too, both must match. |
| `rewrite` | string           | A built-in rewrite, or a replacement template when `regex` is set. |
| `app`     | string           | App that opens the URL, in the same format as `browser`. |
| `args`    | array of strings | Launch arguments for `app`. If `app` is left out, they are passed to `browser` instead of `browser_args`, which is how you send a site to another profile of the same browser. |
| `proxy`   | string           | Proxy for these hosts inside the browser, e.g. `socks5://127.0.0.1:1055`. See [Proxying hosts](#proxying-hosts). |
| `resolver` | string          | Resolves these hosts before handing them to a `socks5://` `proxy`. `tailscale:<socket>` uses the DNS of the userspace `tailscaled` behind the proxy. See [Split DNS](#split-dns-and-private-zones). |

**`match` patterns**

- `*` matches anything, including `/`.
- A pattern **without** a `/` matches only the host, and also matches its
  subdomains: `"zoom.us"` matches `zoom.us` and `acme.zoom.us`, but not
  `notzoom.us`. Add a `*` to take over (`"*.atlassian.net"`).
- A pattern **with** a `/` matches `host/path`: `"github.com/my-org/*"`.
- Hosts are compared case-insensitively; paths are not.

**`rewrite`**

Built-in rewrites:

| name    | turns                                  | into |
|---------|----------------------------------------|------|
| `zoom`  | `https://acme.zoom.us/j/123?pwd=x`     | `zoommtg://acme.zoom.us/join?action=join&confno=123&pwd=x` |
| `teams` | `https://teams.microsoft.com/l/...`    | `msteams:/l/...` |

When a built-in can't convert a URL (for example `zoom.us/signin`), the rule
is skipped and the next rule gets a turn.

With `regex`, `rewrite` is a replacement template using `$1`, `$2`, … (or
`${name}` for named groups).

**`app` together with `rewrite`**

- `app` set: the rewritten URL opens in that app.
- `app` left out, rewritten to a non-web scheme (`zoommtg://`, `linear://`):
  macOS opens it with whatever app handles that scheme.
- `app` left out, rewritten to another web URL: it goes to `browser`.

### Examples

```toml
browser = "Firefox"

[[rule]]
name = "Zoom meetings"
match = ["zoom.us"]
rewrite = "zoom"

[[rule]]
name = "Linear"
regex = '^https://linear\.app/([^/]+/(issue|project|view|team)/.*)$'
rewrite = 'linear://$1'

[[rule]]
name = "Figma"
match = ["figma.com/file/*", "figma.com/design/*"]
app = "Figma"

[[rule]]
name = "Work in Chrome"
match = ["*.atlassian.net", "github.com/my-org/*"]
app = "Google Chrome"

[[rule]]
name = "Work profile"
match = ["*.slack.com", "docs.google.com"]
args = ["--profile-directory=Profile 1"]  # same browser, other profile
```

## Proxying hosts

A rule with `proxy` also sends the hosts it matches through that proxy
inside the browser, not just the links you click. This is for things like a
second Tailscale daemon whose SOCKS proxy reaches a work tailnet:

```toml
[[rule]]
name = "Work tailnet"
match = ["*.corp-tailnet.ts.net", "internal.workco.com"]
args = ["--profile-directory=Profile 1"]
proxy = "socks5://127.0.0.1:1055"
```

Setting up that second daemon as a LaunchAgent is covered in
[docs/tailscale.md](docs/tailscale.md).

Mailroom turns these rules into a PAC (proxy auto-config) script and serves
it at `http://127.0.0.1:17923/proxy.pac` while the menubar app is running.
Everything else goes direct.

To use it, tick **Use as System Proxy** in the menu. This sets the PAC as the
automatic proxy for every enabled network service (Wi-Fi, Ethernet, VPNs), and
Chromium browsers follow the system proxy settings by default. Safari and other
apps that use the system proxy follow it too. Unticking it only turns off
services that point at Mailroom's PAC. If the box is unticked on a new network
(a dock you hadn't used before, say), tick it again to cover that network.

To use the PAC in one browser only, launch it fully quit with the flag
instead:

```sh
open -a Vivaldi --args --proxy-pac-url=http://127.0.0.1:17923/proxy.pac
```

Check it at `vivaldi://net-internals/#proxy`. `mailroom pac` prints the script.

- `proxy` takes `socks5://`, `socks4://`, `http://` or `https://`, with a
  port. Use `socks5://` for Tailscale, so tailnet names resolve on the proxy's
  side.
- A rule with only `proxy` (no `app`, `args` or `rewrite`) changes the
  browser's routing but not where clicked links go.
- The proxy only uses a rule's host patterns. Browsers give PAC scripts the
  host of an https URL but not its path, so path patterns (anything with a
  `/`) and `regex` are left out of the PAC. They still route clicked links, and
  Mailroom shows a warning in the menu and the log (and from `mailroom test`).
- The PAC applies to the whole browser (or, as the system proxy, to every app
  that uses it), every profile included, so keep
  proxied rules to the hosts that need the proxy. The first time a config
  has a proxy, the menubar icon gets a dot and a menu item explaining this.
  Once you've read it, it doesn't come back.
- Browsers cache the PAC. After changing a proxied rule, click **Re-apply
  settings** in `vivaldi://net-internals/#proxy` (or restart the browser).
- If the config has an error, Mailroom keeps serving the last good PAC.

### Split DNS and private zones

A userspace `tailscaled`'s SOCKS5 server only knows MagicDNS names. It
resolves any other name with macOS's resolver, which never sees the
tailnet's split DNS. So names in a private zone served through a subnet
router (a Route 53 private zone like `*.corp.local`, for example) time out
through the proxy, even though `tailscale dns query` answers them. Names
ending in `.local` are worse still: macOS sends them to multicast DNS.

Add a `resolver` to the rule, `tailscale:` followed by the daemon's `--socket`:

```toml
[[rule]]
name = "Work tailnet"
match = ["corp.local", "corp-tailnet.ts.net"]
proxy = "socks5://127.0.0.1:1055"
resolver = "tailscale:~/.local/share/tailscale-work/tailscaled.sock"
```

The PAC then sends these hosts to Mailroom's own SOCKS5 relay at
`127.0.0.1:17924`. It looks each name up with that daemon's resolver
(through its LocalAPI, the way `tailscale dns query` does), then hands the
daemon the IP address. If the lookup fails, the name is passed on as before.
Answers are cached for their DNS TTL (at least 5 seconds).

- Check a name without a browser: `mailroom resolve svc.corp.local`.
- The relay runs only while the menubar app is running, the same as the PAC.
- Tools outside the browser can use it too:
  `curl --socks5-hostname 127.0.0.1:17924 http://svc.corp.local:8080/`.

## Menubar

- **Default Browser**: ticked when Mailroom is the default. Click it to claim
  the default.
- **Use as System Proxy**: points macOS's automatic proxy setting at the
  PAC. See [Proxying hosts](#proxying-hosts).
- **Bypass Rules**: sends every link straight to `browser`.
- **Recent**: the last 10 links and where each one went. Click one to reopen it
  in your browser.
- **Show Log**: `$XDG_STATE_HOME/mailroom/mailroom.log`.

## Limits

- Links clicked *inside* a browser stay in that browser; the OS never sees them.
- The app icon source is `macos/appicon.png`. `make app` removes its white
  background and builds `AppIcon.icns`.
