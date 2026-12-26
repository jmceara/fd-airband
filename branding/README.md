# fd-airband: logo and icons

*[Português](README.pt.md)*

Every picture that identifies this program comes from this folder. Before adding or changing a logo, an icon or a favicon anywhere, find the place in the tables below and copy the file named there.

The mark is a pilot headset in light turquoise on a near-black disc, with an aircraft between the ear cups and an orange dot on the microphone; in the name, an orange aircraft dots the "i".

## Current use

| Place | From this folder | To |
|---|---|---|
| Icon of the Windows executable | `app/app.ico` | `cmd/airband/winres/icon.ico` |
| Browser tab and phone shortcut | `web/favicon.ico`, `png/icon-32.png`, `web/apple-touch-icon.png` | `web/icon.ico`, `icon-32.png`, `icon-180.png`, and the same three in `web/login/` |
| Page header | `svg/icon-small.svg` | `web/icon.svg` |
| Sign-in page | `web/apple-touch-icon.png` | `web/login/icon-180.png` |
| Top of the README | `svg/logo-on-light.svg`, `svg/logo-on-dark.svg` | `README.md`, `README.pt.md` |

A place that starts or stops using a picture changes this table in the same change.

## Which file for each place, now or later

| Place | File |
|---|---|
| Light page, document or screen | `svg/logo-on-light.svg` |
| Dark background | `svg/logo-on-dark.svg` |
| Narrow strip, such as a toolbar or a page header | `svg/logo-on-light.svg`, `svg/logo-on-dark.svg` |
| One colour: stamp, engraving, T-shirt | `svg/lockup-black.svg`, `svg/lockup-white.svg`, `svg/symbol-black.svg`, `svg/symbol-white.svg` |
| Windows executable, installer, window | `app/app.ico` |
| macOS application | `app/app.icns` |
| Linux desktop entry and package | `svg/icon.svg`, `png/icon-256.png` |
| Windows notification area | `app/tray-light-taskbar.ico` (light taskbar), `app/tray-dark-taskbar.ico` (dark taskbar) |
| Web page or installable web app | all of `web/` |
| Anything drawn at 40 px or less | `svg/icon-small.svg`, `png/icon-16.png` to `icon-32.png`: redrawn, because the full picture blurs |
| Link preview, repository social image | `social/social-card-1280x640.png` |
| Profile picture | `social/avatar-512.png` |

## Rules

- Colour of the program: `#0c6470`. Orange `#ff9433` is the accent.
- Do not redraw, stretch, recolour or crop the files. Keep free space around the logo of at least half the height of the letter "d".
- Use the logo for a light background only on light, and the one for dark only on dark.
- In interface text the program keeps its written name; the logo does not replace the page title.
- The files are generated and replaced as a set. A size or format that is missing is exported from the SVG, never enlarged from a PNG, and added here and to the table.
- The lettering is Instrument Sans (SIL Open Font License), already turned into outlines: no font file is needed.
