# dotd

A small daemon that keeps your `~/Downloads` folder tidy. New files are moved into folders by type, so PDFs go to `docs/pdf`, images to `images/png`, and so on. Rules can also match file names and send files to folders outside `~/Downloads`.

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

On first run, dotd creates `~/.config/dotd/dotd.yaml` with a categorized set of defaults. It is a YAML file: keys are nested folders, and the innermost key lists the extensions or file names that go there.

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
- A folder can appear only once at each level, and `..` is not allowed.
- The first matching rule wins, but name patterns always win over extensions.

### Matching by name and moving outside Downloads

```yaml
~/Documents/invoices: ["*invoice*.pdf", "*receipt*"]
~/Pictures/screenshots: ["Screenshot*"]
/mnt/usb/movies: .mkv
docs:
  pdf: .pdf
```

- `*` matches any text, `?` matches one character and `[0-9]` matches one character from a set. Case does not matter.
- Write patterns as a quoted list. YAML does not accept an unquoted `*` at the start.
- A pattern must match the whole name. Prefer `"report*.pdf"` over `"report?.pdf"` so that copies like `report1 (1).pdf` match too.
- Folders starting with `~/` or `/` are outside `~/Downloads`. All others are inside it.
- Outside folders only receive files: dotd never scans them or moves anything out of them, so changing a rule does not re-sort files already there.
- Outside your home folder, the parent folder must already exist. This stops dotd from writing to your main disk when a drive is unplugged.

### Naming duplicates

When a file with the same name already exists, the incoming file is renamed and the existing one is left alone. Set the new name for each file type under the reserved `.dotd` key:

```yaml
.dotd:
  duplicate_name:
    default: "{name} ({n}){ext}"           # report (1).txt
    .pdf: "{name}_{n}{ext}"                # report_1.pdf
    .jpg .png: "{name}-{date}-{n}{ext}"    # cat-2026-12-29-1.jpg
    "*invoice*": "{name}-copy{n}{ext}"     # invoice-copy1.pdf
```

- `{name}` is the original name, `{n}` counts up from 1, `{date}` is the day of the move and `{ext}` is the extension with its dot.
- Every template needs `{n}` and must end with `{ext}`.
- Name patterns win over extensions, and types that are not listed use `default`. The whole section is optional.
- For a real folder called `.dotd` at the top level, write `./.dotd`.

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

- dotd checks the modified time of `~/Downloads` and of each destination folder inside it, and only scans when something changed.
- A file is moved only after its size has stopped changing and it has not been modified for 5 seconds, so downloads in progress are left alone.
- Unfinished browser downloads (`.crdownload`, `.part`, `.tmp`) are ignored.
- If a file with the same name already exists, the new one is renamed, by default to `report (1).pdf`. An existing file is never overwritten.
- Moving to another drive copies the file first and deletes the original only once the copy is complete.
- If `dotd.yaml` is unreadable or invalid, nothing is moved and the log says so once (and again when it is fixed).
- Files directly in `~/Downloads` are moved. Destination folders inside `~/Downloads` are also checked: a file whose rule points to a different folder (for example a `.png` in `docs/pdf`) is moved to its rule folder. Other subfolders are not touched.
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
