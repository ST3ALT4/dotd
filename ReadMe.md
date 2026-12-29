# dotd

A small daemon that keeps your `~/Downloads` folder tidy. New files are moved into folders by type, so PDFs go to `docs/pdf`, images to `images/png`, and so on.

![dotd sorting a messy Downloads folder into folders by type](docs/demo.gif)

## Install

Requires Go and a Linux system with systemd.

```bash
git clone https://github.com/ST3ALT4/dotd.git
cd dotd
go build -o ~/.local/bin/dotd .
```

Make sure `~/.local/bin` is in your `PATH`.

## Usage

```bash
dotd start       # start in the background
dotd stop        # stop it
dotd reload      # rescan ~/Downloads against dotd.yaml
dotd status      # is it running? does it start on boot?
dotd install     # start on boot and start now
dotd uninstall   # remove start on boot
dotd run         # run in the foreground
```

To have it start automatically when your system boots, run `dotd install` once.

## Configuration

On first run, dotd creates `~/.config/dotd/dotd.yaml` with a categorized set of defaults. It is a YAML file: keys are nested folders inside `~/Downloads`, and the innermost key lists the extensions that go there.

```yaml
docs:
  pdf: .pdf
  word: .doc .docx .odt .rtf
  excel: .xls .xlsx .ods .csv
images:
  png: .png
  jpg: .jpg .jpeg
video:
  mkv: .mkv
```

The default tree covers `docs`, `images`, `audio`, `video`, `archives`, `installers`, `web` and `code`. Open the file to see every extension.

- Extensions can be separated by spaces or commas, or written as a YAML list (`word: [.doc, .docx]`). The leading dot is optional and case does not matter.
- `docs/pdf: .pdf` also works as shorthand for a nested path.
- Paths must stay inside `~/Downloads` (no absolute paths, no `..`).
- The first matching rule wins, so put overrides above the generic ones.

Edit the file to add your own, then run `dotd reload` to rescan `~/Downloads` immediately (new changes are also picked up automatically):

```bash
dotd reload
```

If the file has a mistake, no files are moved until it is fixed. `dotd reload` prints the error with its line number, and it is also written to the log.

**Upgrading from `dotd.conf`:** that file is no longer read. Rename it before starting the new version:

```bash
mv ~/.config/dotd/dotd.conf ~/.config/dotd/dotd.yaml
```

Most files work unchanged, but lines that used to be skipped silently (such as duplicate keys or invalid paths) are now errors.

Existing config files are never rewritten. To adopt the newer defaults, rename `~/.config/dotd/dotd.yaml` and restart dotd.

## How it works

- dotd checks the modified time of `~/Downloads` and of each destination folder in `dotd.yaml`, and only scans when something changed.
- A file is moved only after its size has stopped changing and it has not been modified for 5 seconds, so downloads in progress are left alone.
- Unfinished browser downloads (`.crdownload`, `.part`, `.tmp`) are ignored.
- If a file with the same name already exists, the new one is renamed, like `report (1).pdf`. An existing file is never overwritten.
- If `dotd.yaml` is unreadable or invalid, nothing is moved and the log says so once (and again when it is fixed).
- Files directly in `~/Downloads` are moved. Destination folders named in `dotd.yaml` are also checked: a file whose extension maps to a different folder (for example a `.png` in `docs/pdf`) is moved to its rule folder. Other subfolders are not touched.
- After editing rules, `dotd reload` rechecks everything, including folders you removed from the config.

## Logs

- Started with `dotd install`: `journalctl --user -u dotd`
- Started with `dotd start`: `~/.config/dotd/dotd.log`

## Uninstall

```bash
dotd uninstall
rm ~/.local/bin/dotd
rm -r ~/.config/dotd
```
