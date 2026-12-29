# dotd

A small Linux daemon that keeps your `~/Downloads` folder tidy. It moves each new file to the folder you chose for its type or name: PDFs to `docs/pdf`, screenshots to `~/Pictures/screenshots`, and so on.

![dotd sorting a messy Downloads folder into folders by type](docs/demo.gif)

- Sorts by extension or by file name (`*invoice*.pdf`)
- Moves files inside `~/Downloads`, elsewhere in your home folder, or to another drive
- Never overwrites a file, and lets you choose how duplicates are named
- Leaves unfinished downloads alone
- Uses one YAML config file

## Install

You need Linux and Go 1.27 or newer. Starting on boot also needs systemd.

```bash
git clone https://github.com/ST3ALT4/dotd.git
cd dotd
go build -o ~/.local/bin/dotd .
```

Make sure `~/.local/bin` is in your `PATH`.

To update later, build again and run `dotd install`, which restarts the service with the new version.

## Quick start

dotd starts sorting as soon as it runs. To try it until the next reboot:

```bash
dotd start
```

To start it now and on every boot:

```bash
dotd install
```

The first run creates `~/.config/dotd/dotd.yaml` with rules for common file types. To review the rules before anything is moved, create that file yourself first.

## Commands

| Command | What it does |
|---|---|
| `dotd start` | start in the background |
| `dotd stop` | stop it (if installed, it starts again on the next boot) |
| `dotd reload` | check the config, then rescan `~/Downloads` |
| `dotd status` | show whether it is running and whether it starts on boot |
| `dotd install` | start on boot, and start now |
| `dotd uninstall` | stop the service and remove start on boot |
| `dotd run` | run in the foreground (used by systemd) |

## Configuration

Edit `~/.config/dotd/dotd.yaml`, then run `dotd reload`. A complete example:

```yaml
.dotd:
  duplicate_name:
    default: "{name} ({n}){ext}"
    .pdf: "{name}_{n}{ext}"

~/Documents/invoices: ["*invoice*.pdf", "*receipt*"]
~/Pictures/screenshots: ["Screenshot*"]

docs:
  pdf: .pdf
  word: .doc .docx .odt
images:
  jpg: .jpg .jpeg
  png: .png
```

`.dotd` holds dotd's own options. Every other key is a folder.

### Folders

| You write | Files go to |
|---|---|
| `docs:` with `pdf: .pdf` below it | `~/Downloads/docs/pdf` |
| `docs/pdf: .pdf` | `~/Downloads/docs/pdf` |
| `~/Documents/pdf: .pdf` | `Documents/pdf` in your home folder |
| `/mnt/usb/movies: .mkv` | `/mnt/usb/movies` |

- A key can appear only once at each level, and `..` is not allowed.
- Folders starting with `~/` or `/` must be at the top level, not inside another folder. For a real folder whose name starts with `~`, write `./~name`.
- **Folders outside `~/Downloads` only receive files.** dotd never scans them or moves anything out of them, so changing a rule does not re-sort files that are already there. The same goes for a folder in `~/Downloads` that is a link to somewhere outside it.
- Outside your home folder, the parent folder must already exist: `/mnt/usb/movies` needs `/mnt/usb`. This helps to avoid filling your main disk when a drive is not mounted.

### Extensions

These all mean the same:

```yaml
word: .doc .docx
```

```yaml
word: [.doc, .docx]
```

```yaml
word:
  - .doc
  - .docx
```

The leading dot is optional and case does not matter. Only the last part of a name counts as its extension, so match `.tar.gz` files with the pattern `"*.tar.gz"`.

### Name patterns

| Pattern | Matches |
|---|---|
| `"*invoice*"` | any name containing "invoice" |
| `"Screenshot*"` | names starting with "Screenshot" |
| `"scan-????.pdf"` | `scan-` plus exactly four characters |
| `"[0-9]*.pdf"` | PDFs whose name starts with a digit |

- A pattern must match the whole file name, including the extension. Case does not matter.
- It needs at least one `*` or `?`.
- Write patterns as a quoted list. In YAML, an unquoted `*` at the start has a different meaning.

### Which rule wins

Name patterns win over extensions, wherever they are in the file. Within each group, the first matching rule wins.

### Duplicate names

When the name is already taken, the incoming file gets a new name and the existing file is left alone. `duplicate_name` sets the new name for each file type:

```yaml
.dotd:
  duplicate_name:
    default: "{name} ({n}){ext}"
    .pdf: "{name}_{n}{ext}"
    .jpg .png: "{name}-{date}-{n}{ext}"
    "*invoice*": "{name}-copy{n}{ext}"
```

| Existing file | The next one becomes |
|---|---|
| `notes.txt` | `notes (1).txt` |
| `report.pdf` | `report_1.pdf` |
| `cat.jpg` | `cat-2026-12-29-1.jpg` |
| `invoice.pdf` | `invoice-copy1.pdf` |

| Placeholder | Value |
|---|---|
| `{name}` | the original name without its extension |
| `{n}` | a counter starting at 1 (required) |
| `{date}` | the day the file is moved |
| `{ext}` | the extension with its dot (required, at the end) |

A renamed file stays in the folder chosen for its original name, even if the new name no longer matches the pattern.

Types you don't list use `default`. Without this section, dotd uses `{name} ({n}){ext}` for everything.

For a real folder called `.dotd` directly in `~/Downloads`, write `./.dotd`.

### Mistakes in the config

If the config has an error, dotd moves nothing until it is fixed. `dotd start`, `dotd status` and `dotd reload` show what is wrong and usually the line:

```
error: config error: /home/you/.config/dotd/dotd.yaml: line 3: duplicate key "pdf"
```

## Upgrading from dotd.conf

Older versions used `~/.config/dotd/dotd.conf`, which is no longer read. Rename it before you start the new version, otherwise the default rules are used:

```bash
mv ~/.config/dotd/dotd.conf ~/.config/dotd/dotd.yaml
```

Most files work unchanged. Lines that used to be skipped silently, such as invalid folders, are now errors. The much older `.pdf = docs/pdf` format must be rewritten as `docs/pdf: .pdf`.

dotd never changes an existing config. To get the current defaults, rename your `dotd.yaml` and restart dotd.

## How it works

- Every 2 seconds dotd checks whether `~/Downloads` itself has changed. Only then does it scan `~/Downloads` and the destination folders inside it.
- A change inside a destination folder does not start a scan. It is picked up at the next change in `~/Downloads`, or when you run `dotd reload`, which always scans everything.
- A file is moved once it is unchanged between two scans and at least 5 seconds old.
- Hidden files, links and unfinished downloads (`.crdownload`, `.part`, `.download`, `.opdownload`, `.partial`, `.tmp`, `.aria2`) are never moved.
- A file waits while its `.part` or `.aria2` file is next to it. Empty files are not moved, because browsers use them to reserve a name.
- Destination folders inside `~/Downloads` are sorted too: a `.png` in `docs/pdf` moves to its own folder. Other subfolders are not touched.
- When moving to another drive, a file waits until no program has it open for writing. The original is deleted only after the copy is complete and only if it has not changed in the meantime.
- Stopping dotd cancels a copy that is in progress. The original stays, and the copy starts again the next time dotd runs. If dotd is killed during a copy, the hidden `.dotd-copy-*` file it leaves behind is removed before the next copy to that folder.

## Troubleshooting

Check the log first. It lists every move and every error.

| Started with | Log |
|---|---|
| `dotd install` | `journalctl --user -u dotd` |
| `dotd start` | `~/.config/dotd/dotd.log` |

- **A file is not moved:** run `dotd reload` to check the config, and make sure a rule matches the file.
- **A move failed**, for example because a drive was missing: fix the cause, then run `dotd reload`.
- **It only starts after you log in:** run `sudo loginctl enable-linger $USER`.

## Uninstall

```bash
dotd stop
dotd uninstall
rm ~/.local/bin/dotd
rm -r ~/.config/dotd
```

Files that were already sorted stay where they are.

## Development

```bash
go vet ./...
go test -race ./...
```
