# KekMail CLI

Temporary email in your terminal. Make a disposable address, sign up somewhere, get the
verification code. No account and no API key. This is the official command-line client of
[KekMail](https://kekmail.com).

```console
$ kekmail new
anna.dewit@kekmail.com
$ kekmail code --wait
482913
```

## Install

**Linux and macOS**

```sh
curl -fsSL https://raw.githubusercontent.com/KekMail/KekMail-CLI/main/install.sh | sh
```

It checks the download's SHA-256 checksum and puts `kekmail` in `~/.local/bin`. Set
`KEKMAIL_INSTALL_DIR` for another folder.

**Windows:** download the `.zip` from the [latest release](https://github.com/KekMail/KekMail-CLI/releases/latest)
and put `kekmail.exe` in a folder that is in your `PATH`.

**With Go 1.26 or newer**

```sh
go install github.com/KekMail/KekMail-CLI/cmd/kekmail@latest
```

Releases are built on GitHub Actions. To check that a download comes from this source code:
`gh attestation verify kekmail_linux_amd64.tar.gz --repo KekMail/KekMail-CLI`

## Commands

| Command | What it does |
|---|---|
| `kekmail new [name]` | Make a new address and use it |
| `kekmail code [--wait]` | Print the newest verification code or confirmation link |
| `kekmail wait` | Wait for the next email and show it |
| `kekmail watch` | Show new mail as it arrives |
| `kekmail inbox` | List your mail |
| `kekmail read [id]` | Show an email: as text, `--html`, or `--raw` with all headers |
| `kekmail download [id]` | Save the attachments of an email |
| `kekmail delete <id>...` | Move emails to the trash |
| `kekmail address [--tag shop]` | Print the current address, or its `name+shop@` variant |
| `kekmail list`, `kekmail use <address>` | See your saved addresses and switch between them |
| `kekmail login <address>` | Open an address you already have |
| `kekmail forget`, `kekmail destroy` | Remove an address from this computer, or delete it for good |
| `kekmail domains` | List the domains you can use |

`kekmail help <command>` shows the options. `-a <address>` uses another saved address for one
command; its first letters are enough.

## Examples

Two accounts, for testing access control:

```sh
ATTACKER=$(kekmail new)
VICTIM=$(kekmail new)
kekmail code --wait -a "$VICTIM"
```

Open the confirmation link of one site:

```sh
curl -L "$(kekmail code --wait --link --from example.com)"
```

An address per site, to see later who leaked it:

```sh
kekmail address --tag example
```

Every email as one line of JSON:

```sh
kekmail watch --json | jq -r '[.from_address, .subject, .code] | @tsv'
```

The whole source of the newest email, with headers:

```sh
kekmail read --raw > mail.eml
```

## In scripts

Results go to standard output, everything else to standard error. Most commands take `--json`.

| Exit code | Meaning |
|---|---|
| 0 | It worked |
| 1 | An error: no connection, or KekMail refused it |
| 2 | Wrong command or option |
| 3 | No such email (yet), or the wait timed out |
| 130 | Stopped with Ctrl+C |

`kekmail code --wait` prints each code once. It also takes a code that arrived up to 15 minutes
before you ran it (`--max-age`), so it doesn't matter if the email was faster than you.

| Variable | Use |
|---|---|
| `KEKMAIL_ADDRESS` | The saved address to use |
| `KEKMAIL_TOKEN` | Use this mailbox token, without anything saved. For CI |
| `KEKMAIL_PASSWORD` | The password for `kekmail login` |
| `KEKMAIL_CONFIG_DIR` | Where addresses are saved |

## Good to know

- Addresses, passwords and tokens are saved in `mailboxes.json` in your configuration folder
  (`~/.config/kekmail` on Linux), readable only by you. Anyone with that file can read your mail.
- KekMail only receives mail. An address nobody uses for 30 days is released: its old mail is
  deleted and anyone can create it again. Don't use one for an account you want to keep.
- Text in emails is cleaned before it is printed, so an email can't send commands to your
  terminal. `--raw` and `--html` give the exact bytes when you save them to a file or a pipe.
- The CLI talks only to `api.kekmail.com`, and has no tracking.
- You can make 30 addresses an hour per connection.

## Development

```sh
go test ./...
go run ./cmd/kekmail help
```

It uses the public [REST API](https://kekmail.com/api-docs). To release, push a tag such as
`v1.2.3`: GitHub Actions tests, builds and publishes it.

[MIT license](LICENSE)
