# Changelog

All notable changes to this project will be documented in this file.

## [1.4.1] - 2026-12-28

### Fixed
- Return the messages of the 404 and 405 responses in Turkish, like every other API message

## [1.4.0] - 2026-12-28

### Changed
- Rename the default branch from `master` to `main`; the download commands in the README use the new name

## [1.3.0] - 2026-12-28

### Added
- Accept internationalized domains such as `çiğköfte.com` and convert them to punycode
- `error_code` field in failed `/check` responses, so a client can tell a missing domain from an unreachable DNS server

### Changed
- Unsupported HTTP methods get a JSON 405 response with an `Allow` header
- Installer: root owns the install directory, the binary and `.env`, so editing `.env` needs `sudo`; an update applies this to existing servers
- Remove `build.bat`; on Windows use Docker or `go build`
- Run every development and CI command through `make`
- Scan with gosec and govulncheck on every push and weekly, and let Dependabot propose updates
- Pin the GoReleaser version in the release workflow
- Add a security policy with private vulnerability reporting
- Correct the network requirement for the default DNS servers in the README

### Fixed
- Query the DNS server directly, so the hosts file and search suffixes no longer cause false "not blocked" results
- Ask again over TCP when a DNS reply does not fit in UDP
- Accept domains with a punycode top-level domain
- Strip the query, the fragment and a trailing dot from the domain input
- Report and skip invalid DNS server and block-page addresses instead of using them silently
- Use one configuration for a whole check, so a reload during the query cannot report a blocked domain as not blocked
- Log every DNS server that fails, also when a later one answers
- Return clear messages for an unreadable or oversized POST body
- Reload `.env` when an older backup is restored and after its permissions are corrected
- Report `hot_reload` as true only when a `.env` file exists
- Installer: stop when the release archive cannot be verified
- Installer: open the configured SSH ports before enabling ufw or firewalld, and stop when they cannot be read
- Installer: serve the API on the server IP when no domain is given
- Installer: start the certificate renewal timer on the RHEL family
- Installer: continue on HTTP when certbot cannot be installed
- Installer: let nginx reach the application under SELinux
- Installer: serve the nginx site over IPv6 too

## [1.2.0] - 2026-12-28

### Added
- Docker image for amd64 and arm64 at `ghcr.io/kilimcininkoroglu/btk-sorgu-go`, and a `compose.yaml` that runs it on `127.0.0.1:8630`

### Changed
- Build the Docker image and check its health on every CI run

## [1.1.1] - 2026-12-28

### Changed
- Add the MIT license and ship it in the release archives
- Rewrite the README against the current code and installer
- Publish the CHANGELOG section of a version as its release notes

### Fixed
- Wait for in-flight requests before exiting on a stop signal
- Installer: download the requested release instead of one named after the distribution version, which made every install fail
- Installer: exit 0 after a successful install
- Installer: restart the service when an update replaces the binary
- Installer: keep an existing nginx site file, with its HTTPS and manual settings, on an update
- Installer: put a domain entered at the prompt into the nginx site so certbot can install the certificate
- Installer: stop describing port 8080 as localhost-only

## [1.1.0] - 2026-12-28

### Changed
- Bump Go floor to 1.27.5 to clear called stdlib CVEs
- Enforce a cyclomatic complexity limit of 10 in `make lint` and `build.bat lint`
- Add a daily workflow that deletes leftover artifacts and stale caches
- State the Go 1.27.5 build requirement in README

### Fixed
- Report a malformed .env file instead of silently ignoring the load error

## [1.0.7] - 2026-07-27

### Changed
- Bump Go floor to 1.26.5 to clear called stdlib CVEs

## [1.0.6] - 2026-07-27

### Fixed
- Handle JSON encode error in the invalid-body path and annotate false-positive log-injection warnings

## [1.0.5] - 2026-07-25

### Fixed
- Enable EPEL before installing certbot on RHEL-family distros
- Keep installation running over HTTP when certbot fails instead of aborting

## [1.0.4] - 2026-07-25

### Added
- Automated Linux installer (install.sh) with nginx reverse proxy, firewall, and optional Let's Encrypt TLS

### Changed
- Make install.sh the single source for the systemd unit (remove static service files)
- Move installer to repo root and merge docs into a single README
- Restrict release builds to Linux (amd64, arm64)
- Localize make and build.bat help output to Turkish

## [1.0.3] - 2026-07-25

### Changed
- Translate all code comments to English (log and user-facing strings stay Turkish)
- Add unit tests for core functions, config, and handlers
- Cover subdomain preservation and validation in cleanDomain

### Fixed
- Preserve www prefix in cleanDomain so www and non-www are queried as separate DNS records

## [1.0.2] - 2026-07-24

### Changed
- Adopt `any` alias and `strings.SplitSeq` per go vet modernize hints
- Pin GitHub Actions to commit SHAs
- Note reverse-proxy rate limiting for /check in README
- Update and restructure installation and README documentation

### Fixed
- Log JSON encode errors in all handlers
- Strip www prefix case-insensitively in cleanDomain
- Return generic DNS failure message to clients
- Widen server WriteTimeout to cover worst-case DNS latency
- Cap POST body size with http.MaxBytesReader

## [1.0.1] - 2026-03-21

### Added
- --version flag for CLI binary verification

### Changed
- Replace emoji log prefixes with plain text tags ([INFO], [WARN], [OK])
- Compile domain validation regex once at package level for better performance

### Fixed
- Use godotenv.Overload() to enable hot-reload of existing environment variables
- Return 404 for unknown paths instead of catch-all root handler
- Handle case-insensitive protocol prefixes in cleanDomain
- Handle IPv6 addresses correctly in DNS server port detection

## [1.0.0] - 2026-03-21

### Added
- BTK DNS query API endpoint for checking blocked domains
- Build scripts for Windows and Linux
- Godotenv dependency for .env file loading
- Linux systemd service installation guide
- CI/CD pipeline with GitHub Actions and GoReleaser
- Graceful shutdown and HTTP timeouts
- RFC 1035 compliant domain validation
- Panic recovery for watchConfigFile goroutine
- Hot-reload configuration from .env file

### Changed
- Simplified API response structure
- Adapted build files and CI/CD pipeline to project
- Updated build references in README and systemd files
- Updated README to professional emoji-free format

### Fixed
- Return HTTP 400 status code on error responses
- Return JSON parse error to user on POST body failure
- Remove os.Clearenv() to preserve system environment variables
- Fix indirect dependency markers with go mod tidy
- Add automatic Go path detection to build.bat
