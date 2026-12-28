#!/usr/bin/env bash
#
# Automated installer for btk-sorgu-go on Linux servers.
# Downloads the latest (or a given) release, installs it under /opt, configures
# a systemd service, sets up an nginx reverse proxy, opens the firewall (80/443),
# and optionally enables Let's Encrypt TLS.
#
# Usage:
#   sudo ./install.sh [VERSION]
#   curl -fsSL <raw-url>/install.sh | sudo bash
#
# Environment variables (optional, enable non-interactive runs):
#   VERSION     Release tag to install (e.g. v1.0.3). Empty = latest.
#   DOMAIN      Domain name for nginx server_name and TLS.
#   EMAIL       Contact email for Let's Encrypt.
#   ENABLE_SSL  "1" to request a Let's Encrypt certificate (requires DOMAIN).

set -euo pipefail

# --- Constants -------------------------------------------------------------
REPO="KilimcininKorOglu/btk-sorgu-go"
INSTALL_DIR="/opt/btk-sorgu-go"
SERVICE_NAME="btk-sorgu"
SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
APP_PORT="8080"

# --- Logging helpers -------------------------------------------------------
log()  { printf '[INFO] %s\n' "$*"; }
warn() { printf '[WARN] %s\n' "$*" >&2; }
ok()   { printf '[OK] %s\n' "$*"; }
die()  { printf '[WARN] %s\n' "$*" >&2; exit 1; }

# --- Pre-flight: require root ---------------------------------------------
if [[ "${EUID}" -ne 0 ]]; then
	die "Bu script root yetkisi gerektirir. 'sudo' ile çalıştırın."
fi

# --- Inputs (arg or env) ---------------------------------------------------
VERSION="${1:-${VERSION:-}}"
DOMAIN="${DOMAIN:-}"
EMAIL="${EMAIL:-}"
ENABLE_SSL="${ENABLE_SSL:-}"

# detectDistro sets PKG_MANAGER, SERVICE_USER, FIREWALL from /etc/os-release
detectDistro() {
	[[ -r /etc/os-release ]] || die "/etc/os-release bulunamadı, dağıtım algılanamıyor."
	local id like
	# Source in a subshell: os-release also sets VERSION, which would replace the release tag to install
	# shellcheck disable=SC1091
	id="$(. /etc/os-release && printf '%s' "${ID:-}")"
	# shellcheck disable=SC1091
	like="$(. /etc/os-release && printf '%s' "${ID_LIKE:-}")"
	case "${id} ${like}" in
	*debian* | *ubuntu*)
		PKG_MANAGER="apt-get"
		SERVICE_USER="www-data"
		FIREWALL="ufw"
		;;
	*rhel* | *centos* | *fedora* | *rocky* | *almalinux*)
		if command -v dnf >/dev/null 2>&1; then PKG_MANAGER="dnf"; else PKG_MANAGER="yum"; fi
		SERVICE_USER="nobody"
		FIREWALL="firewalld"
		;;
	*)
		die "Desteklenmeyen dağıtım: ID=${id} ID_LIKE=${like}"
		;;
	esac
	log "Dağıtım: ${id} (paket: ${PKG_MANAGER}, kullanıcı: ${SERVICE_USER}, firewall: ${FIREWALL})"
}

# detectArch sets ARCH (amd64|arm64) from uname -m
detectArch() {
	local m
	m="$(uname -m)"
	case "${m}" in
	x86_64 | amd64) ARCH="amd64" ;;
	aarch64 | arm64) ARCH="arm64" ;;
	*) die "Desteklenmeyen mimari: ${m}" ;;
	esac
	log "Mimari: ${ARCH}"
}

# ensureCommand installs the package providing a command when it is missing
ensureCommand() {
	local cmd="$1" pkg="${2:-$1}"
	command -v "${cmd}" >/dev/null 2>&1 && return 0
	log "'${cmd}' bulunamadı, kuruluyor (${pkg})..."
	if [[ "${PKG_MANAGER}" == "apt-get" ]]; then
		apt-get update -qq
		DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "${pkg}"
	else
		"${PKG_MANAGER}" install -y -q "${pkg}"
	fi
}

# resolveVersion echoes the release tag to install (latest when VERSION empty)
resolveVersion() {
	if [[ -n "${VERSION}" ]]; then
		printf '%s' "${VERSION}"
		return 0
	fi
	local tag
	tag="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" |
		grep '"tag_name"' | head -1 | sed -E 's/.*"tag_name" *: *"([^"]+)".*/\1/')"
	[[ -n "${tag}" ]] || die "En son sürüm GitHub API'den alınamadı."
	printf '%s' "${tag}"
}

# downloadAndInstall downloads the release archive, verifies its checksum,
# and installs the binary plus .env under INSTALL_DIR
downloadAndInstall() {
	local tag="$1"
	local archive="btk-sorgu-go_linux_${ARCH}.tar.gz"
	local base="https://github.com/${REPO}/releases/download/${tag}"
	# Global, because the EXIT trap runs after this function's locals are gone
	TMP_DIR="$(mktemp -d)"
	trap 'rm -rf "${TMP_DIR}"' EXIT
	local tmp="${TMP_DIR}"

	log "İndiriliyor: ${tag} (${archive})"
	curl -fsSL -o "${tmp}/${archive}" "${base}/${archive}" || die "Arşiv indirilemedi: ${base}/${archive}"

	# Every release has a checksums file, so an archive that cannot be verified is not installed
	curl -fsSL -o "${tmp}/checksums.txt" "${base}/checksums.txt" ||
		die "checksums.txt indirilemedi, arşiv doğrulanamadığı için kurulum durduruldu: ${base}/checksums.txt"
	log "SHA256 doğrulanıyor..."
	(cd "${tmp}" && grep " ${archive}\$" checksums.txt | sha256sum -c -) ||
		die "Sağlama toplamı doğrulaması başarısız."
	ok "Sağlama toplamı doğrulandı."

	tar -xzf "${tmp}/${archive}" -C "${tmp}" || die "Arşiv açılamadı."
	[[ -f "${tmp}/btk-sorgu" ]] || die "Arşiv içinde 'btk-sorgu' binary'si bulunamadı."

	# Root takes the directory first, because earlier versions gave it to the service account
	install -d -o root -g root -m 0755 "${INSTALL_DIR}"
	# Install binary under the arch-suffixed name the systemd unit expects
	BINARY_PATH="${INSTALL_DIR}/btk-sorgu_linux_${ARCH}"
	install -m 0755 "${tmp}/btk-sorgu" "${BINARY_PATH}"
	ok "Binary kuruldu: ${BINARY_PATH}"

	# Create .env from the example only when absent (idempotent, preserves edits)
	if [[ ! -f "${INSTALL_DIR}/.env" ]]; then
		install -m 0640 "${tmp}/.env.example" "${INSTALL_DIR}/.env"
		ok ".env oluşturuldu (varsayılan PORT=${APP_PORT})."
	else
		log ".env zaten mevcut, korunuyor."
	fi
}

# setupService writes the systemd unit and starts the service
setupService() {
	log "systemd servisi yapılandırılıyor..."
	# RHEL-family lacks ProtectSystem=strict friendliness on old systemd; use full there
	local protectSystem="strict"
	[[ "${FIREWALL}" != "firewalld" ]] || protectSystem="full"

	cat >"${SERVICE_FILE}" <<EOF
[Unit]
Description=BTK Engel Kontrol API
Documentation=https://github.com/${REPO}
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
WorkingDirectory=${INSTALL_DIR}
ExecStart=${BINARY_PATH}
Restart=always
RestartSec=5
EnvironmentFile=${INSTALL_DIR}/.env
NoNewPrivileges=true
ProtectSystem=${protectSystem}
ProtectHome=true
PrivateTmp=true
StandardOutput=journal
StandardError=journal
SyslogIdentifier=${SERVICE_NAME}

[Install]
WantedBy=multi-user.target
EOF

	# systemd reads .env as root, so the service account may read it but never replace it.
	# chown -R changes a symbolic link itself, not its target.
	chown -R "root:${SERVICE_USER}" "${INSTALL_DIR}"
	if [[ -L "${INSTALL_DIR}/.env" ]]; then
		warn "${INSTALL_DIR}/.env bir sembolik bağlantı, hedef dosyanın izinleri değiştirilmedi. Bağlantıyı siz oluşturmadıysanız silin."
	else
		chmod 0640 "${INSTALL_DIR}/.env"
	fi
	systemctl daemon-reload
	systemctl enable "${SERVICE_NAME}"
	# restart also starts a stopped unit; "enable --now" would keep the old binary running on an update
	systemctl restart "${SERVICE_NAME}"
	ok "Servis başlatıldı: ${SERVICE_NAME}"
}

# siteServerNames echoes the server_name values of the nginx site file on one line
siteServerNames() {
	sed -n 's/^[[:space:]]*server_name[[:space:]]\{1,\}\([^;]*\);.*/\1/p' "${NGINX_CONF}" | tr '\n' ' '
}

# siteHasTLS succeeds when the nginx site file serves a certificate
siteHasTLS() {
	grep -q '^[[:space:]]*ssl_certificate[[:space:]]' "${NGINX_CONF}"
}

# keepNginxSite succeeds when an existing site file already serves DOMAIN, or when no DOMAIN is given.
# Rewriting it would drop the certbot lines and the operator's own directives.
keepNginxSite() {
	[[ -f "${NGINX_CONF}" ]] || return 1
	[[ -n "${DOMAIN}" ]] || return 0
	[[ " $(siteServerNames) " == *" ${DOMAIN} "* ]]
}

# writeNginxSite writes the reverse proxy site file
writeNginxSite() {
	local serverName="${DOMAIN:-_}" listenIPv6=""
	# nginx refuses to start with an IPv6 listener when the kernel has IPv6 disabled
	[[ ! -e /proc/net/if_inet6 ]] || listenIPv6="    listen [::]:80;"
	cat >"${NGINX_CONF}" <<EOF
server {
    listen 80;
${listenIPv6}
    server_name ${serverName};

    location / {
        proxy_pass http://127.0.0.1:${APP_PORT};
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
    }
}
EOF
}

# makeDefaultSite lets a site without a domain answer every address of the server. "server_name _"
# is no wildcard: nginx sends such a request to the default server of the port, which is the
# distribution's own page on Fedora and EL8.
makeDefaultSite() {
	[[ "$(siteServerNames)" == "_ " ]] || return 0
	local listen80='^[[:space:]]*listen[[:space:]]+([^;]*:)?80[[:space:]]([^;]*[[:space:]])?default_server' other
	other="$(grep -lsE "${listen80}" /etc/nginx/conf.d/*.conf /etc/nginx/sites-enabled/* |
		grep -vE "/${SERVICE_NAME}(\.conf)?\$" | head -1)" || true
	if [[ -n "${other}" ]]; then
		warn "80 portunun varsayılan sitesi ${other} dosyasında tanımlı. API'ye IP adresiyle erişmek için DOMAIN verin veya o ayarı kaldırın."
		return 0
	fi
	sed -i -E 's/^([[:space:]]*listen (\[::\]:)?80);/\1 default_server;/' "${NGINX_CONF}"
	# EL8 marks its own site as the default, and nginx refuses to start with two of them
	if grep -qE "${listen80}" /etc/nginx/nginx.conf; then
		cp -p /etc/nginx/nginx.conf /etc/nginx/nginx.conf.btk-sorgu.bak
		sed -i -E "/${listen80}/s/[[:space:]]+default_server//" /etc/nginx/nginx.conf
		log "nginx.conf içindeki varsayılan site ayarı kaldırıldı (yedek: /etc/nginx/nginx.conf.btk-sorgu.bak)."
	fi
}

# allowNginxProxy lets nginx connect to the app port under SELinux. The policy of the
# RHEL family denies it by default, and nginx then answers every request with 502.
allowNginxProxy() {
	command -v getenforce >/dev/null 2>&1 || return 0
	[[ "$(getenforce)" != "Disabled" ]] || return 0
	ensureCommand setsebool policycoreutils
	setsebool -P httpd_can_network_relay 1 || die "SELinux izni verilemedi: httpd_can_network_relay"
	log "SELinux: nginx'in ${APP_PORT} portuna bağlanmasına izin verildi."
}

# setupNginx installs nginx and configures a reverse proxy to the local app
setupNginx() {
	ensureCommand nginx nginx
	allowNginxProxy
	if [[ -d /etc/nginx/sites-available ]]; then
		NGINX_CONF="/etc/nginx/sites-available/${SERVICE_NAME}"
	else
		NGINX_CONF="/etc/nginx/conf.d/${SERVICE_NAME}.conf"
	fi

	if keepNginxSite; then
		log "nginx site dosyası zaten mevcut, korunuyor: ${NGINX_CONF}"
	else
		writeNginxSite
		log "nginx site dosyası yazıldı: ${NGINX_CONF}"
	fi

	# Enable the site on Debian-style layouts
	if [[ -d /etc/nginx/sites-enabled ]]; then
		ln -sf "${NGINX_CONF}" "/etc/nginx/sites-enabled/${SERVICE_NAME}"
		# Drop the default site so server_name _ works predictably
		rm -f /etc/nginx/sites-enabled/default
	fi
	makeDefaultSite

	nginx -t || die "nginx yapılandırması geçersiz."
	systemctl enable --now nginx
	systemctl reload nginx
	ok "nginx reverse proxy yapılandırıldı (80 -> 127.0.0.1:${APP_PORT})."
}

# sshPorts echoes the ports sshd listens on, and nothing on a server without sshd
sshPorts() {
	command -v sshd >/dev/null 2>&1 || return 0
	sshd -T | sed -n 's/^listenaddress .*:\([0-9]\{1,\}\)$/\1/p' | sort -u
}

# setupFirewall opens 80/443 (never 8080). The app listens on all interfaces, so the firewall keeps 8080 closed.
setupFirewall() {
	local ports port
	if [[ "${FIREWALL}" == "ufw" ]]; then
		ensureCommand ufw ufw
		if ! ufw status | grep -q "Status: active"; then
			# Allow SSH first so enabling ufw cannot lock out the session
			ufw allow OpenSSH 2>/dev/null || ufw allow 22/tcp
			# "sshd -T" needs this directory, which is missing while a socket-activated sshd is idle
			install -d -m 0755 /run/sshd
			ports="$(sshPorts)" || die "SSH portu 'sshd -T' ile okunamadı, erişiminiz kesilmesin diye ufw etkinleştirilmedi."
			for port in ${ports}; do ufw allow "${port}/tcp"; done
			ufw --force enable
		fi
		ufw allow 80/tcp
		ufw allow 443/tcp
	else
		ensureCommand firewall-cmd firewalld
		if ! systemctl is-active --quiet firewalld; then
			# firewalld opens port 22 only, so starting it could lock out the session
			ports="$(sshPorts)" || die "SSH portu 'sshd -T' ile okunamadı, erişiminiz kesilmesin diye firewalld başlatılmadı."
			for port in ${ports}; do firewall-offline-cmd --add-port="${port}/tcp"; done
		fi
		systemctl enable --now firewalld
		firewall-cmd --permanent --add-service=http
		firewall-cmd --permanent --add-service=https
		firewall-cmd --reload
	fi
	ok "Firewall: 80/443 açıldı (8080 dışa kapalı)."
}

# installCertbot installs certbot and its nginx plugin. Its caller tests the result, which turns
# "set -e" off in here, so the steps are joined with && to stop at the first failure.
installCertbot() {
	if [[ "${PKG_MANAGER}" == "apt-get" ]]; then
		ensureCommand certbot certbot &&
			DEBIAN_FRONTEND=noninteractive apt-get install -y -qq python3-certbot-nginx
	else
		# certbot lives in EPEL on the RHEL family; enable it first
		"${PKG_MANAGER}" install -y -q epel-release || warn "epel-release kurulamadı, certbot bulunamayabilir."
		ensureCommand certbot certbot &&
			"${PKG_MANAGER}" install -y -q python3-certbot-nginx
	fi
}

# enableCertRenewal starts the certbot timer, which the packages of the RHEL family leave stopped
enableCertRenewal() {
	local timer="certbot.timer"
	[[ "${PKG_MANAGER}" == "apt-get" ]] || timer="certbot-renew.timer"
	if systemctl enable --now "${timer}"; then
		ok "Sertifika otomatik yenileniyor (${timer})."
	else
		warn "Sertifika otomatik yenilenmeyecek: ${timer} başlatılamadı. Elle çalıştırın: systemctl enable --now ${timer}"
	fi
}

# maybeSetupTLS optionally obtains a Let's Encrypt certificate via certbot
maybeSetupTLS() {
	if [[ -z "${ENABLE_SSL}" ]] && siteHasTLS; then
		log "HTTPS zaten kurulu, mevcut ayar korunuyor."
		# Earlier versions of this script did not start the timer
		if grep -q '^[[:space:]]*ssl_certificate[[:space:]]\{1,\}/etc/letsencrypt/' "${NGINX_CONF}"; then enableCertRenewal; fi
		return 0
	fi
	# Ask interactively only when ENABLE_SSL was not preset and we have a TTY
	if [[ -z "${ENABLE_SSL}" && -t 0 ]]; then
		read -r -p "Let's Encrypt ile HTTPS (443) kurulsun mu? [e/H]: " answer
		case "${answer}" in
		e | E | evet | yes | y | Y) ENABLE_SSL="1" ;;
		*) ENABLE_SSL="0" ;;
		esac
	fi
	[[ "${ENABLE_SSL}" == "1" ]] || {
		log "SSL adımı atlandı (HTTP/80 üzerinden çalışıyor)."
		return 0
	}

	if [[ -z "${DOMAIN}" && -t 0 ]]; then
		read -r -p "Domain adı (örn. sorgu.example.com): " DOMAIN
		# certbot needs a server_name that matches the domain entered here
		[[ -z "${DOMAIN}" ]] || setupNginx
	fi
	[[ -n "${DOMAIN}" ]] || {
		warn "DOMAIN belirtilmedi, SSL atlanıyor."
		return 0
	}
	if [[ -z "${EMAIL}" && -t 0 ]]; then
		read -r -p "Let's Encrypt iletişim e-postası: " EMAIL
	fi

	# Service and nginx are already up; a TLS failure should not abort the install.
	# Warn and keep serving over HTTP/80 instead of dying.
	if ! installCertbot; then
		warn "certbot kurulamadı; kurulum HTTP/80 üzerinden çalışmaya devam ediyor."
		warn "Sorunu giderdikten sonra script'i yeniden çalıştırın: sudo DOMAIN=${DOMAIN} ENABLE_SSL=1 bash install.sh"
		return 0
	fi

	local emailArgs=(--register-unsafely-without-email)
	[[ -n "${EMAIL}" ]] && emailArgs=(-m "${EMAIL}")
	if certbot --nginx -d "${DOMAIN}" "${emailArgs[@]}" --agree-tos --redirect --non-interactive; then
		ok "HTTPS etkinleştirildi: https://${DOMAIN}"
		enableCertRenewal
	else
		warn "certbot ile sertifika alınamadı; kurulum HTTP/80 üzerinden çalışmaya devam ediyor."
		warn "Sorunu giderdikten sonra elle çalıştırın: certbot --nginx -d ${DOMAIN}"
	fi
}

# verifyNginx checks that nginx forwards the health endpoint to the app
verifyNginx() {
	local host scheme="http" port="80" code
	host="${DOMAIN:-$(siteServerNames | cut -d ' ' -f 1)}"
	[[ "${host}" != "_" ]] || host="localhost"
	if siteHasTLS; then scheme="https" port="443"; fi
	# -k: this checks the forwarding, not the certificate
	code="$(curl -sk -o /dev/null -w '%{http_code}' --resolve "${host}:${port}:127.0.0.1" "${scheme}://${host}/health")" || true
	if [[ "${code}" == "200" ]]; then
		ok "nginx istekleri servise iletiyor."
	else
		warn "nginx üzerinden /health yanıtı alınamadı (HTTP ${code}). 'journalctl -u nginx' ve /var/log/nginx/error.log ile inceleyin."
	fi
}

# verifyInstall checks the service is up and answering on the health endpoint
verifyInstall() {
	systemctl is-active --quiet "${SERVICE_NAME}" || die "Servis aktif değil. 'journalctl -u ${SERVICE_NAME}' ile inceleyin."
	if curl -fsS "http://127.0.0.1:${APP_PORT}/health" >/dev/null 2>&1; then
		ok "Sağlık kontrolü başarılı: /health yanıt veriyor."
	else
		warn "Servis aktif ama /health yanıtı alınamadı, logları kontrol edin."
	fi
}

main() {
	detectDistro
	detectArch
	ensureCommand curl curl
	ensureCommand tar tar

	local tag
	tag="$(resolveVersion)"
	log "Kurulacak sürüm: ${tag}"

	downloadAndInstall "${tag}"
	setupService
	setupNginx
	setupFirewall
	maybeSetupTLS
	verifyInstall
	verifyNginx

	# Read the address from the site file, because a kept file can serve a domain and TLS not given in this run
	local scheme="http" host
	host="${DOMAIN:-$(siteServerNames | cut -d ' ' -f 1)}"
	[[ "${host}" != "_" ]] || host="<sunucu-ip>"
	if siteHasTLS; then scheme="https"; fi
	printf '\n'
	ok "Kurulum tamamlandı."
	log "Erişim: ${scheme}://${host}/  (servis: ${SERVICE_NAME}, port ${APP_PORT})"
	log "Yönetim: systemctl status ${SERVICE_NAME} | journalctl -u ${SERVICE_NAME} -f"
}

main "$@"
