# Repository Guidelines

## Project Structure & Module Organization
- `cmd/`: Go entry points (`cmd/tracker`, `cmd/alerter`, `cmd/nc-scraper`).
- `pkg/`: Core tracker logic and region implementations (e.g., `pkg/va/abc`, `pkg/nc/wake`).
- `index.html`: Web UI markup and CSS, with a Content-Security-Policy that forbids inline scripts.
- `app.js`: All UI JavaScript and map logic; attach event handlers here, never inline.
- `cloudflare/` and `k8s/`: Deployment docs and Kubernetes manifests.
- `config.example.js`, `subscriptions.example.json`: Local config templates; copy to `config.js`/`subscriptions.json`.
- `test/`: Sample inventory and subscription JSONs for manual comparisons.
- `screenshots/`, `logo*.svg`, `favicon.svg`: UI assets.

## Build, Test, and Development Commands
- `go build -o tracker ./cmd/tracker`: Build the tracker binary.
- `./tracker -va -wake`: Run both VA ABC and Wake County scrapers.
- `./tracker -output my-inventory.json`: Custom output file name.
- `python3 -m http.server 8000`: Serve the UI locally after generating `inventory.json`.
- `docker buildx build --platform linux/amd64,linux/arm64 -t bourbontracker .`: Build multi-arch image.
- `docker build -t bourbontracker . && docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker`: Optionally build and run a local image (non-root) that writes inventory files to `./out`. No images are published.

## Coding Style & Naming Conventions
- Go code follows standard Go conventions; format with `gofmt`.
- Package names are lowercase; exported identifiers use `CamelCase`.
- Keep UI logic in `app.js` consistent with Go normalization rules (see `pkg/tracker`).

## Testing Guidelines
- No automated test suite in this repo.
- Use `test/` JSON fixtures to diff outputs when changing tracker logic.
- Smoke test: run `./tracker` and open `index.html` via the local server to verify map filters.

## Commit & Pull Request Guidelines
- Commit messages follow Conventional Commits (e.g., `feat(ui): add filter` or `build(deps): bump ...`).
- PRs should include a concise description, linked issue (if any), and screenshots for UI changes.

## Security & Configuration Tips
- Do not commit secrets; use `config.js` and `subscriptions.json` locally.
- Google Maps API keys are injected during deployment; keep local keys out of git history.
