# Themes

The web UI has a light theme and a dark theme. By default it follows the operating system setting (`prefers-color-scheme`). It changes immediately when the system setting changes, also while a page is open.

## Choose a theme

Use the **Auto / Light / Dark** menu in the header. The browser keeps the choice in `localStorage` under the key `theme`. The server does not receive the choice. No cookie stores it, and it is not linked to a vehicle. **Auto** removes the stored value.

The choice applies per browser profile. Private windows and browsers that block storage keep it only for the current page.

## How it works

- `app.css` sets `color-scheme: light dark` and defines every color with `light-dark()`. Without script, the UI follows the system theme.
- `/static/theme.js` loads in `<head>` before the page renders. It sets `data-theme` on `<html>` from the stored choice, so the page never shows the wrong theme first. The menu stays hidden when script does not run.
- The Content Security Policy allows only same-origin scripts: `default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'`.

Colors meet WCAG AA contrast (4.5:1 for text, 3:1 for field borders) in both themes. The cell-group and temperature tiles use the same shades in both themes, so a report reads the same in light and dark.

## Vehicle information

Packtrace does not infer a model or battery size from the VIN. Select the connection profile for your vehicle in Car Scanner. The current [supported signals](capture.md) and channel limits still apply. The snapshot ratio compares the gateway estimate with a fixed 77 kWh reference. It cannot establish battery health.

## PDF

PDF reports always use the light print layout. The UI theme does not change them.
