# Home Lab Index

A responsive, local-only landing page for homelab links and nested categories. The app has no accounts or LAN authentication and is intended for a trusted network.

## Run with Docker Compose

```sh
mkdir -p config
cp index.yaml.example config/index.yaml
docker compose up --build
```

Open `http://localhost:8080`. The configuration is stored at `/config/index.yaml` inside the container.

## Run locally

Build the frontend once first (the Go binary embeds `web/dist`):

```sh
cd web
npm install
npm run build
cd ..
```

Terminal 1:

```sh
CONFIG_PATH=/tmp/index.yaml go run .
```

Terminal 2 (for frontend hot reload):

```sh
cd web
npm run dev
```

Open `http://localhost:5173`. Vite proxies `/api` requests to port 8080.

## Configuration

`index.yaml` contains the page title, optional theme (`catppuccin-latte`, `catppuccin-frappe`, `catppuccin-macchiato`, or `catppuccin-mocha`), optional default `poll_interval` (in seconds), and a recursive `root` category. Entries may be `link`, `link_checked`, or `category` items.

```yaml
title: Home Lab
theme: catppuccin-mocha
poll_interval: 60
root:
  name: Home
  items:
    - type: link
      name: Main Router
      url: http://192.168.1.1
      icon: mdi:router-network

    - type: link_checked
      name: Example Health Check
      url: http://192.168.1.20
      health_url: http://192.168.1.20/health
      poll_interval: 30

    - type: category
      name: Tasmota
      icon: mdi:lightbulb
      items: []
```

`link_checked` items are polled periodically by the backend (defaulting to `url` if `health_url` is omitted, and to the top-level `poll_interval` if per-item `poll_interval` is omitted) and display a green or red frame around their icon once checked.

Optionally, `health_match` sets a regular expression evaluated against the health response (fetched with GET, up to 4 KB). When it matches, the tile shows the icon from `match_icon` instead of the item's regular icon (for example, pair `mdi:lightbulb-outline` with `mdi:lightbulb`); when it does not match, the regular icon stays. The green/red frame keeps indicating reachability, independent of the matched state. This works for any service that reports a state in its response body, for example a Tasmota device:

```yaml
    - type: link_checked
      name: Kitchen Outlet
      url: http://192.168.1.50
      icon: mdi:lightbulb-outline
      health_url: http://192.168.1.50/cm?cmnd=Power
      health_match: '"POWER"\s*:\s*"ON"'
      match_icon: mdi:lightbulb
```

IDs are generated automatically from entry names and are not stored in YAML. Icon names use `mdi:<icon-name>` (from Material Design Icons, e.g. `mdi:router-network`, `mdi:lightbulb`, `mdi:home-automation`, `mdi:server`, `mdi:nas`, `mdi:lan`, `mdi:devices`); missing or unknown names render as a letter fallback.

The header provides quick search (click the magnifying glass or press `/`) and an edit mode (pencil icon). The visual editor can add, edit, reorder, and remove entries, adjust global settings (title, root breadcrumb label, default poll interval, and Catppuccin theme), manage trusted CA certificates, import and export YAML, and reload a directly edited file. Imports and edits are validated and written atomically.

## Custom CA Certificates (HTTPS Health Checks)

If your homelab services use HTTPS signed by an internal CA (such as Caddy's local CA), `homelab-index` automatically trusts any PEM `.crt` / `.pem` files in `/config/ca/` (appended to the system CA pool):

- **Via the UI**: Open Edit mode → **Settings** → **Upload CA** to upload your CA certificate (for example Caddy's `root.crt`). Uploaded certificates are stored in `/config/ca/` and persist across container restarts.
- **Via Docker volume**: Mount your CA certificate directly into `/config/ca/` (e.g. `- ./caddy/pki/authorities/local/root.crt:/config/ca/caddy.crt:ro`).

## Backup

Back up the mounted `config/` directory, or use **Export YAML** in edit mode.

## Credits & Third-Party Licenses

Built with Go, [gopkg.in/yaml.v3](https://github.com/go-yaml/yaml) (MIT / Apache-2.0), [React](https://react.dev/) (MIT), [Material Design Icons (`@mdi/js`)](https://pictogrammers.com/library/mdi/) (Apache-2.0 / MIT), and [Catppuccin](https://catppuccin.com/) color palettes (MIT). See [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) for full attribution details.

## License

MIT — see [LICENSE](LICENSE).
