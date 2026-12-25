<p align="center">
  <a href="https://kekmail.com"><img src=".github/assets/banner.webp" alt="KekMail: temporary email in your terminal. kekmail new makes an address, kekmail code --wait prints the verification code." width="100%"></a>
</p>

<p align="center">
  <a href="https://github.com/KekMail/KekMail-CLI/releases/latest"><img src="https://img.shields.io/github/v/release/KekMail/KekMail-CLI?style=flat-square&color=741AE8&label=release" alt="Latest release"></a>
  <img src="https://img.shields.io/badge/Linux%20%C2%B7%20macOS%20%C2%B7%20Windows-741AE8?style=flat-square" alt="Linux, macOS and Windows">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-741AE8?style=flat-square" alt="MIT license"></a>
</p>

<p align="center">
  <a href="#install"><b>Install</b></a> &nbsp;·&nbsp;
  <a href="#get-a-code-in-10-seconds"><b>Quick start</b></a> &nbsp;·&nbsp;
  <a href="#commands"><b>Commands</b></a> &nbsp;·&nbsp;
  <a href="#recipes"><b>Recipes</b></a> &nbsp;·&nbsp;
  <a href="#scripts-and-ci"><b>Scripts</b></a> &nbsp;·&nbsp;
  <a href="https://kekmail.com"><b>kekmail.com</b></a>
</p>

Make a disposable email address, sign up somewhere, and get the verification code without
leaving your terminal. It's free, with **no account and no API key**.

- ⚡ **Live:** codes show up the moment the email arrives
- 🎯 **Just the code:** `kekmail code --wait` prints the code or confirmation link, nothing else
- 👥 **Many addresses:** keep several and switch between them
- 🕵️ **Spot leaks:** give every site its own `name+site@` address
- 🔍 **Full source:** see raw emails with all their headers
- 🤖 **Made for scripts:** JSON output and fixed exit codes

## Install

**Linux and macOS**

```sh
curl -fsSL https://raw.githubusercontent.com/KekMail/KekMail-CLI/main/install.sh | sh
```

**Windows and manual downloads**

| System | Download |
|---|---|
| 🪟 Windows | [Most PCs](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_windows_amd64.zip) · [ARM](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_windows_arm64.zip) |
| 🍎 macOS | [Apple silicon (M1 or newer)](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_darwin_arm64.tar.gz) · [Intel](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_darwin_amd64.tar.gz) |
| 🐧 Linux | [x86-64](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_linux_amd64.tar.gz) · [ARM64](https://github.com/KekMail/KekMail-CLI/releases/latest/download/kekmail_linux_arm64.tar.gz) |

Extract the file and put `kekmail` (`kekmail.exe` on Windows) in a folder that is in your `PATH`.

**With Go 1.26 or newer**

```sh
go install github.com/KekMail/KekMail-CLI/cmd/kekmail@latest
```

<details>
<summary><b>Is the download safe?</b></summary>
<br>

The install script checks the SHA-256 checksum and puts `kekmail` in `~/.local/bin`. Set
`KEKMAIL_INSTALL_DIR` for another folder.

Releases are built from this source code on GitHub Actions. To check that yourself:

```sh
gh attestation verify kekmail_linux_amd64.tar.gz --repo KekMail/KekMail-CLI
```

The Windows program isn't signed with a paid certificate, so Windows may warn about an unknown
publisher.

</details>

## Get a code in 10 seconds

```console
$ kekmail new
anna.dewit@kekmail.com

# sign up somewhere with that address, then:

$ kekmail code --wait
482913
```

## Commands

**📬 Mail**

| Command | What it does |
|---|---|
| `kekmail code --wait` | Wait for the verification code or confirmation link and print it |
| `kekmail wait` | Wait for the next email and show it |
| `kekmail watch` | Show new mail as it arrives |
| `kekmail inbox` | List your mail |
| `kekmail read [id]` | Show an email: as text, `--html`, or `--raw` with all headers |
| `kekmail download [id]` | Save the attachments of an email |
| `kekmail delete <id>...` | Move emails to the trash |

**🏷️ Addresses**

| Command | What it does |
|---|---|
| `kekmail new [name]` | Make a new address and use it |
| `kekmail address [--tag shop]` | Print the current address, or its `name+shop@` variant |
| `kekmail list` | List your saved addresses |
| `kekmail use <address>` | Switch to another saved address |
| `kekmail login <address>` | Open an address you already have |
| `kekmail forget [address]` | Remove an address from this computer only |
| `kekmail destroy [address]` | Delete an address and all its mail for good |
| `kekmail domains` | List the domains you can use |

`kekmail help <command>` shows all options. Add `-a <address>` to use another saved address for
one command; its first letters are enough.

## Recipes

**Two accounts, for testing access control**

```sh
ATTACKER=$(kekmail new)
VICTIM=$(kekmail new)
kekmail code --wait -a "$VICTIM"
```

**Open the confirmation link of one site**

```sh
curl -L "$(kekmail code --wait --link --from example.com)"
```

**One address per site, to see later who leaked it**

```sh
kekmail address --tag example
```

**Follow new mail as JSON**

```sh
kekmail watch --json | jq -r '[.from_address, .subject, .code] | @tsv'
```

**Save the newest email with all its headers**

```sh
kekmail read --raw > mail.eml
```

## Scripts and CI

Results go to standard output, everything else to standard error. Most commands take `--json`.
`kekmail code --wait` prints each code once, and also takes a code that arrived up to 15 minutes
before you ran it (`--max-age`).

<details>
<summary><b>Exit codes</b></summary>
<br>

| Code | Meaning |
|---|---|
| `0` | It worked |
| `1` | An error: no connection, or KekMail refused it |
| `2` | Wrong command or option |
| `3` | No such email (yet), or the wait timed out |
| `130` | Stopped with Ctrl+C |

</details>

<details>
<summary><b>Environment variables</b></summary>
<br>

| Variable | Use |
|---|---|
| `KEKMAIL_ADDRESS` | The saved address to use |
| `KEKMAIL_TOKEN` | Use this mailbox token, without anything saved. For CI |
| `KEKMAIL_PASSWORD` | The password for `kekmail login` |
| `KEKMAIL_CONFIG_DIR` | Where addresses are saved |

</details>

## Good to know

> [!IMPORTANT]
> An address nobody uses for 30 days is released: its old mail is deleted and anyone can create it
> again. Don't use one for an account you want to keep.

- **Receive only.** KekMail never sends mail.
- **Private.** The CLI talks only to `api.kekmail.com` and has no tracking.
- **Safe to read.** Text in emails is cleaned before it is printed, so an email can't send commands
  to your terminal. `--raw` and `--html` give the exact bytes when you save them to a file or pipe.
- **Saved on your computer.** Addresses and passwords are in `mailboxes.json` in your configuration
  folder (`~/.config/kekmail` on Linux). Anyone with that file can read your mail.
- **Limit.** 30 new addresses an hour per connection.

## More KekMail

[Web inbox](https://inbox.kekmail.com) · [Chrome extension](https://kekmail.com/api-docs#chrome-extension) ·
[Telegram bot](https://t.me/KekMail_bot) · [REST API](https://kekmail.com/api-docs) ·
[MCP server for AI assistants](https://kekmail.com/api-docs#mcp)

## Contributing

Found a bug or missing something? [Open an issue](https://github.com/KekMail/KekMail-CLI/issues).

```sh
go test ./...
go run ./cmd/kekmail help
```

Pushing a tag such as `v1.2.3` tests, builds and publishes a release.

<p align="center"><sub>Released under the <a href="LICENSE">MIT license</a> · Made by <a href="https://kekmail.com">KekMail</a></sub></p>
