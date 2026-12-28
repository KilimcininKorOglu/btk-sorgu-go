package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/joho/godotenv"
	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/idna"
)

// Build variables (injected via ldflags)
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

// maxDomainLength is the longest domain name DNS allows in text form
const maxDomainLength = 253

// RFC 1035 compliant domain validation regex (compiled once).
// The top-level domain is either letters only or a punycode label (xn--).
var domainRegex = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+([a-zA-Z]{2,63}|[xX][nN]--[a-zA-Z0-9-]{0,58}[a-zA-Z0-9])$`)

// Config holds the application configuration (hot-reload supported)
type Config struct {
	mu             sync.RWMutex
	DNSServers     []string
	BlockedIPs     []string
	ServerLocation string
}

// Global config instance
var config = &Config{
	DNSServers:     []string{"195.175.39.39:53", "195.175.39.40:53"},
	BlockedIPs:     []string{"195.175.254.2", "2a01:358:4014:a00::3"},
	ServerLocation: "Unknown",
}

// GetDNSServers returns the DNS server list in a thread-safe way
func (c *Config) GetDNSServers() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]string, len(c.DNSServers))
	copy(result, c.DNSServers)
	return result
}

// GetBlockedIPs returns the blocked IP list in a thread-safe way
func (c *Config) GetBlockedIPs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make([]string, len(c.BlockedIPs))
	copy(result, c.BlockedIPs)
	return result
}

// GetServerLocation returns the server location in a thread-safe way
func (c *Config) GetServerLocation() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ServerLocation
}

// configSnapshot holds values that belong to one version of the configuration
type configSnapshot struct {
	dnsServers     []string
	blockedIPs     []string
	serverLocation string
}

// snapshot returns copies of all values under one lock. Separate getter calls can return
// values from before and after a reload.
func (c *Config) snapshot() configSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return configSnapshot{
		dnsServers:     slices.Clone(c.DNSServers),
		blockedIPs:     slices.Clone(c.BlockedIPs),
		serverLocation: c.ServerLocation,
	}
}

// loadConfig loads configuration from the .env file and the process environment.
// A missing .env is valid. A .env that cannot be read or parsed and every invalid
// list value are returned as an error after the valid values are applied. A list
// without a valid value keeps its previous content.
func (c *Config) loadConfig() error {
	var envErr error
	if err := godotenv.Overload(); err != nil && !errors.Is(err, os.ErrNotExist) {
		envErr = fmt.Errorf(".env okunamadı: %w", err)
	}
	dnsServers, dnsErr := readList("BTK_DNS_SERVERS", normalizeDNSServer)
	blockedIPs, blockedErr := readList("BTK_BLOCKED_IPS", normalizeIP)

	c.mu.Lock()
	defer c.mu.Unlock()

	if len(dnsServers) > 0 {
		c.DNSServers = dnsServers
	}
	if len(blockedIPs) > 0 {
		c.BlockedIPs = blockedIPs
	}

	// Server location (convert spaces to underscores)
	if location := os.Getenv("SERVER_LOCATION"); location != "" {
		c.ServerLocation = strings.ReplaceAll(location, " ", "_")
	}

	return errors.Join(envErr, dnsErr, blockedErr)
}

// readList reads a comma-separated environment variable and returns its normalized
// valid values, with an error that names each invalid value
func readList(name string, normalize func(string) (string, bool)) ([]string, error) {
	var values []string
	var errs []error
	for _, item := range parseCommaSeparated(os.Getenv(name)) {
		value, ok := normalize(item)
		if !ok {
			errs = append(errs, fmt.Errorf("%s içindeki geçersiz değer atlandı: %q", name, item))
			continue
		}
		values = append(values, value)
	}
	return values, errors.Join(errs...)
}

// dnsServerNameRegex matches a DNS server given by host name. The last label starts
// with a letter, so an incomplete IPv4 address does not pass as a name.
var dnsServerNameRegex = regexp.MustCompile(`^([a-zA-Z0-9_-]+\.)*[a-zA-Z_][a-zA-Z0-9_-]*$`)

// normalizeDNSServer returns the server as host:port. Port 53 is the default, and an
// IPv6 address without a port may be written with or without brackets.
func normalizeDNSServer(server string) (string, bool) {
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		host, port = server, "53"
		if strings.HasPrefix(server, "[") && strings.HasSuffix(server, "]") {
			host = server[1 : len(server)-1]
		}
	}
	if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return "", false
	}
	if _, err := netip.ParseAddr(host); err != nil && !dnsServerNameRegex.MatchString(host) {
		return "", false
	}
	return net.JoinHostPort(host, port), true
}

// normalizeIP returns the address in the form resolveDNS uses, so equal addresses compare equal
func normalizeIP(ip string) (string, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	return addr.String(), true
}

// parseCommaSeparated converts a comma-separated string into a slice
func parseCommaSeparated(s string) []string {
	var result []string
	for item := range strings.SplitSeq(s, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			result = append(result, item)
		}
	}
	return result
}

// envFile is the configuration file in the working directory
const envFile = ".env"

// hotReloadActive reports whether there is a .env file to reload. A container that is
// configured only by environment variables has none.
func hotReloadActive() bool {
	_, err := os.Stat(envFile)
	return err == nil
}

// watchConfigFile watches the .env file and reloads on changes
func watchConfigFile() {
	// Panic recovery - log if the goroutine crashes
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[WARN] watchConfigFile panic: %v", r)
			log.Println("[WARN] Hot-reload devre dışı kaldı, uygulama çalışmaya devam ediyor")
		}
	}()

	last := readEnvState(envState{})

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		last = reloadIfChanged(last)
	}
}

// envState is what the watcher compares to find a change of the .env file. An older
// modification time is a change too, because a restored backup keeps its own time.
// chmod and chown keep the time, so a corrected permission shows only in readable.
type envState struct {
	modTime  int64
	readable bool
}

// readEnvState returns the current state of the .env file, or last when there is no file
func readEnvState(last envState) envState {
	info, err := os.Stat(envFile)
	if err != nil {
		return last
	}
	file, err := os.Open(envFile)
	if err == nil {
		err = file.Close()
	}
	return envState{modTime: info.ModTime().UnixNano(), readable: err == nil}
}

// reloadIfChanged reloads the configuration when the state of the .env file is not last,
// and returns the state to compare with next
func reloadIfChanged(last envState) envState {
	state := readEnvState(last)
	if state == last {
		return last
	}
	log.Println("[INFO] .env dosyası değişti, konfigürasyon yeniden yükleniyor...")

	if err := config.loadConfig(); err != nil {
		log.Printf("[WARN] Konfigürasyon yükleme hatası: %v", err)
	} else {
		log.Printf("[OK] Konfigürasyon güncellendi:")
		log.Printf("   DNS Servers: %v", config.GetDNSServers())
		log.Printf("   Blocked IPs: %v", config.GetBlockedIPs())
		log.Printf("   Server Location: %s", config.GetServerLocation())
	}
	return state
}

// DNSResponse is the API response structure (simplified, no duplication)
type DNSResponse struct {
	Domain         string   `json:"domain"`
	Timestamp      int64    `json:"timestamp"`
	Success        bool     `json:"success"`
	IsBlocked      bool     `json:"is_blocked"`
	DNSServer      string   `json:"dns_server,omitempty"`
	ResolvedIPs    []string `json:"resolved_ips,omitempty"`
	BlockedIP      string   `json:"blocked_ip,omitempty"`
	Error          string   `json:"error,omitempty"`
	ErrorCode      string   `json:"error_code,omitempty"`
	QueryTime      string   `json:"query_time,omitempty"`
	ResponseTimeMs float64  `json:"response_time_ms,omitempty"`
	ServerLocation string   `json:"server_location,omitempty"`
}

// Values of the error_code field. Clients branch on them, so they must not change.
const (
	codeDomainRequired = "domain_required"
	codeInvalidDomain  = "invalid_domain"
	codeInvalidJSON    = "invalid_json"
	codeDomainNotFound = "domain_not_found"
	codeDNSUnreachable = "dns_unreachable"
)

// failed returns the response as a failure with the given code and message
func (r DNSResponse) failed(code, message string) DNSResponse {
	r.Success = false
	r.ErrorCode = code
	r.Error = message
	return r
}

// checkDomain checks whether the given domain is blocked by BTK
func checkDomain(domain string) DNSResponse {
	startTime := time.Now()
	response := DNSResponse{
		Domain:    domain,
		Timestamp: time.Now().Unix(),
	}

	// Domain validation
	if domain == "" {
		return response.failed(codeDomainRequired, "Domain parametresi boş olamaz")
	}

	// Domain cleaning (http://, https:// and path removed, www. preserved)
	domain = cleanDomain(domain)
	response.Domain = domain

	// Domain format validation
	if !isValidDomain(domain) {
		return response.failed(codeInvalidDomain, "Geçersiz domain formatı")
	}

	// The query can take seconds, and a reload in that time must not mix two configurations
	settings := config.snapshot()
	resolvedIPs, usedServer, err := lookupDomain(domain, settings.dnsServers)
	if errors.Is(err, errDomainNotFound) {
		return response.failed(codeDomainNotFound, "Domain için DNS kaydı bulunamadı")
	}
	if err != nil {
		// lookupDomain has logged the detailed errors, the client gets a generic message
		return response.failed(codeDNSUnreachable, "DNS çözümlemesi başarısız")
	}

	response.Success = true
	response.DNSServer = strings.TrimSuffix(usedServer, ":53")
	response.ResolvedIPs = resolvedIPs

	// Block check (from config)
	isBlocked, blockedIP := checkIfBlocked(resolvedIPs, settings.blockedIPs)
	response.IsBlocked = isBlocked
	if isBlocked {
		response.BlockedIP = blockedIP
	}

	processingTime := time.Since(startTime)

	// Additional info
	response.QueryTime = time.Now().Format("15:04:05.000")
	response.ResponseTimeMs = float64(processingTime.Microseconds()) / 1000.0
	response.ServerLocation = settings.serverLocation

	return response
}

// lookupDomain asks the given DNS servers in order and returns the addresses with
// the server that gave them. A "no such domain" answer is final; every other error
// is logged and moves on to the next server.
func lookupDomain(domain string, dnsServers []string) ([]string, string, error) {
	err := errors.New("no DNS server is configured")
	for _, dnsServer := range dnsServers {
		var ips []string
		ips, err = resolveDNS(domain, dnsServer)
		if err == nil || errors.Is(err, errDomainNotFound) {
			return ips, dnsServer, err
		}
		// domain is already validated by isValidDomain (RFC 1035 regex), which rejects CR/LF and control chars.
		log.Printf("[WARN] DNS sunucusu %s yanıt vermedi (%s): %v", dnsServer, domain, err) // #nosec G706 -- domain is RFC 1035 validated, no CR/LF possible
	}
	return nil, "", err
}

// errDomainNotFound reports that the DNS server answered and the domain has no address
var errDomainNotFound = errors.New("no such domain or no address record")

// dnsTimeout limits all queries to one DNS server
var dnsTimeout = 5 * time.Second

// dnsUDPSize is the largest UDP reply the queries announce (EDNS0)
const dnsUDPSize = 1232

// resolveDNS asks the given DNS server for the IPv4 and IPv6 addresses of the domain.
// It does not use net.Resolver, because that answers from the hosts file first and
// retries a missing domain with the search suffixes of the machine.
func resolveDNS(domain, dnsServer string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dnsTimeout)
	defer cancel()

	types := [...]dnsmessage.Type{dnsmessage.TypeA, dnsmessage.TypeAAAA}
	var ips [len(types)][]string
	var errs [len(types)]error
	var wg sync.WaitGroup
	for i, recordType := range types {
		wg.Go(func() { ips[i], errs[i] = queryDNS(ctx, domain, dnsServer, recordType) })
	}
	wg.Wait()

	if found := slices.Concat(ips[:]...); len(found) > 0 {
		return found, nil
	}
	err := errors.Join(errs[:]...)
	if err == nil || errors.Is(err, errDomainNotFound) {
		return nil, errDomainNotFound
	}
	return nil, err
}

// queryDNS asks for one record type over UDP, and again over TCP when the reply is truncated
func queryDNS(ctx context.Context, domain, dnsServer string, recordType dnsmessage.Type) ([]string, error) {
	query, err := newDNSQuery(domain, recordType)
	if err != nil {
		return nil, err
	}
	reply, err := query.exchange(ctx, "udp", dnsServer)
	if err == nil && reply.header.Truncated {
		reply, err = query.exchange(ctx, "tcp", dnsServer)
	}
	if err != nil {
		return nil, err
	}

	switch reply.header.RCode {
	case dnsmessage.RCodeSuccess:
		return reply.addresses()
	case dnsmessage.RCodeNameError:
		return nil, errDomainNotFound
	default:
		return nil, fmt.Errorf("dns server %s returned %v", dnsServer, reply.header.RCode)
	}
}

// dnsQuery is one packed question with the values its reply must repeat
type dnsQuery struct {
	id       uint16
	question dnsmessage.Question
	packed   []byte
}

// newDNSQuery packs a recursive query with a random ID
func newDNSQuery(domain string, recordType dnsmessage.Type) (dnsQuery, error) {
	name, err := dnsmessage.NewName(domain + ".")
	if err != nil {
		return dnsQuery{}, err
	}
	var id [2]byte
	if _, err := rand.Read(id[:]); err != nil {
		return dnsQuery{}, err
	}
	var edns dnsmessage.ResourceHeader
	if err := edns.SetEDNS0(dnsUDPSize, dnsmessage.RCodeSuccess, false); err != nil {
		return dnsQuery{}, err
	}

	query := dnsQuery{
		id:       binary.BigEndian.Uint16(id[:]),
		question: dnsmessage.Question{Name: name, Type: recordType, Class: dnsmessage.ClassINET},
	}
	message := dnsmessage.Message{
		ID:               query.id,
		RecursionDesired: true,
		Questions:        []dnsmessage.Question{query.question},
		Additionals:      []dnsmessage.Resource{{Header: edns, Body: &dnsmessage.OPTResource{}}},
	}
	query.packed, err = message.Pack()
	return query, err
}

// exchange sends the query over the given network and returns the matching reply
func (q dnsQuery) exchange(ctx context.Context, network, dnsServer string) (reply dnsReply, err error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, network, dnsServer)
	if err != nil {
		return dnsReply{}, err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()

	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return dnsReply{}, err
		}
	}
	if network == "tcp" {
		return q.exchangeTCP(conn)
	}
	return q.exchangeUDP(conn)
}

// exchangeUDP skips every packet that does not answer the query, because anyone can send one
func (q dnsQuery) exchangeUDP(conn net.Conn) (dnsReply, error) {
	if _, err := conn.Write(q.packed); err != nil {
		return dnsReply{}, err
	}
	buf := make([]byte, dnsUDPSize)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return dnsReply{}, err
		}
		if reply, err := q.parseReply(buf[:n]); err == nil {
			return reply, nil
		}
	}
}

// exchangeTCP uses the two-byte length prefix of DNS over TCP
func (q dnsQuery) exchangeTCP(conn net.Conn) (dnsReply, error) {
	length := len(q.packed)
	if length < 0 || length > math.MaxUint16 {
		return dnsReply{}, errors.New("dns query is too long")
	}
	framed := binary.BigEndian.AppendUint16(nil, uint16(length))
	if _, err := conn.Write(append(framed, q.packed...)); err != nil {
		return dnsReply{}, err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return dnsReply{}, err
	}
	message := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, message); err != nil {
		return dnsReply{}, err
	}
	return q.parseReply(message)
}

// parseReply returns an error unless the message is a reply to this query
func (q dnsQuery) parseReply(message []byte) (dnsReply, error) {
	var reply dnsReply
	var err error
	if reply.header, err = reply.parser.Start(message); err != nil {
		return dnsReply{}, err
	}
	question, err := reply.parser.Question()
	if err != nil {
		return dnsReply{}, err
	}
	sameName := strings.EqualFold(question.Name.String(), q.question.Name.String())
	if !reply.header.Response || reply.header.ID != q.id || !sameName ||
		question.Type != q.question.Type || question.Class != q.question.Class {
		return dnsReply{}, errors.New("dns reply does not match the query")
	}
	// Go does not order this call against a read of reply in one return statement
	err = reply.parser.SkipAllQuestions()
	return reply, err
}

// dnsReply is a checked reply whose parser stands at the answer section
type dnsReply struct {
	header dnsmessage.Header
	parser dnsmessage.Parser
}

// addresses returns the A and AAAA records of the answer section and skips the others
func (r *dnsReply) addresses() ([]string, error) {
	var ips []string
	for {
		header, err := r.parser.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return ips, nil
		}
		if err != nil {
			return nil, err
		}
		switch header.Type {
		case dnsmessage.TypeA:
			var record dnsmessage.AResource
			record, err = r.parser.AResource()
			ips = append(ips, netip.AddrFrom4(record.A).String())
		case dnsmessage.TypeAAAA:
			var record dnsmessage.AAAAResource
			record, err = r.parser.AAAAResource()
			ips = append(ips, netip.AddrFrom16(record.AAAA).String())
		default:
			err = r.parser.SkipAnswer()
		}
		if err != nil {
			return nil, err
		}
	}
}

// checkIfBlocked checks whether the IP list contains a BTK block IP
func checkIfBlocked(ips []string, blockedIPs []string) (bool, string) {
	for _, ip := range ips {
		for _, blockedIP := range blockedIPs {
			if ip == blockedIP {
				return true, blockedIP
			}
		}
	}
	return false, ""
}

// cleanDomain strips the protocol, path, query, fragment and one trailing dot from the domain.
// The www. prefix is preserved: www and non-www are separate DNS records that must be queryable independently.
func cleanDomain(domain string) string {
	domain = strings.TrimSpace(domain)
	lower := strings.ToLower(domain)
	if strings.HasPrefix(lower, "https://") {
		domain = domain[len("https://"):]
	} else if strings.HasPrefix(lower, "http://") {
		domain = domain[len("http://"):]
	}
	if end := strings.IndexAny(domain, "/?#"); end != -1 {
		domain = domain[:end]
	}

	// A single trailing dot only marks the name as absolute
	return strings.TrimSuffix(toPunycode(domain), ".")
}

// toPunycode converts an internationalized domain to the ASCII form that DNS uses, by the
// same rules as browsers. An ASCII domain is returned unchanged, because the conversion
// rejects some names that exist in DNS. A name that cannot be converted is also returned
// unchanged and then fails isValidDomain.
func toPunycode(domain string) string {
	runes := utf8.RuneCountInString(domain)
	// The conversion time grows with the square of the length, so an oversized name is not converted
	if runes == len(domain) || runes > maxDomainLength {
		return domain
	}
	ascii, err := idna.Lookup.ToASCII(domain)
	if err != nil {
		return domain
	}
	return ascii
}

// isValidDomain checks whether the domain format is valid
func isValidDomain(domain string) bool {
	if len(domain) == 0 || len(domain) > maxDomainLength {
		return false
	}
	return domainRegex.MatchString(domain)
}

// maxBodyBytes is the largest POST body /check reads
const maxBodyBytes = 1024

// bodyErrorMessage tells the client how to correct a POST body that could not be decoded.
// The decoder error is not sent, because it is English text about Go types.
func bodyErrorMessage(err error) string {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return fmt.Sprintf("İstek gövdesi en fazla %d byte olabilir", tooLarge.Limit)
	}
	return `Geçersiz JSON gövdesi, beklenen biçim: {"domain": "example.com"}`
}

// handleCheck is the /check endpoint handler
func handleCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

	if r.Method == "OPTIONS" {
		w.WriteHeader(http.StatusOK)
		return
	}

	domain := r.URL.Query().Get("domain")

	if r.Method == "POST" {
		var req struct {
			Domain string `json:"domain"`
		}
		// Limit the request body (prevent memory exhaustion)
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			// JSON parse error - notify the user
			if domain == "" {
				response := DNSResponse{Timestamp: time.Now().Unix()}.
					failed(codeInvalidJSON, bodyErrorMessage(err))
				w.WriteHeader(http.StatusBadRequest)
				if err := json.NewEncoder(w).Encode(response); err != nil {
					log.Printf("JSON encode hatası: %v", err)
				}
				return
			}
		} else if domain == "" {
			domain = req.Domain
		}
	}

	response := checkDomain(domain)

	// Appropriate HTTP status code on error
	if !response.Success {
		w.WriteHeader(http.StatusBadRequest)
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		log.Printf("JSON encode hatası: %v", err)
	}
}

// handleHealth is the /health endpoint handler
func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(map[string]any{
		"status":    "healthy",
		"timestamp": time.Now().Unix(),
		"version":   version,
	}); err != nil {
		log.Printf("JSON encode hatası: %v", err)
	}
}

// handleConfig is the /config endpoint handler - shows the current configuration
func handleConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"dns_servers":     config.GetDNSServers(),
		"blocked_ips":     config.GetBlockedIPs(),
		"server_location": config.GetServerLocation(),
		"hot_reload":      hotReloadActive(),
	}); err != nil {
		log.Printf("JSON encode hatası: %v", err)
	}
}

// handleRoot is the / endpoint handler
func handleRoot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"name":        "BTK Engel Kontrol API",
		"version":     version,
		"description": "Türkiye'de BTK tarafından engellenen domainleri kontrol eden API",
		"endpoints": map[string]string{
			"GET /check?domain={domain}": "Domain engel durumunu kontrol et",
			"GET /health":                "API sağlık durumu",
			"GET /config":                "Güncel konfigürasyonu görüntüle",
		},
		"dns_servers": config.GetDNSServers(),
		"blocked_ips": config.GetBlockedIPs(),
		"features": map[string]any{
			"hot_reload":         hotReloadActive(),
			"config_file":        envFile,
			"reload_interval_ms": 2000,
		},
	}); err != nil {
		log.Printf("JSON encode hatası: %v", err)
	}
}

// writeError writes a JSON error response with the given status
func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": message}); err != nil {
		log.Printf("JSON encode hatası: %v", err)
	}
}

// allowMethods answers every method that is not listed with HTTP 405 and an Allow header
func allowMethods(handler http.HandlerFunc, methods ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(methods, r.Method) {
			w.Header().Set("Allow", strings.Join(methods, ", "))
			writeError(w, http.StatusMethodNotAllowed, "Bu endpoint bu HTTP method'unu desteklemiyor")
			return
		}
		handler(w, r)
	}
}

// newMux registers the endpoints with the methods they support
func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", allowMethods(handleRoot, http.MethodGet, http.MethodHead))
	mux.HandleFunc("/check", allowMethods(handleCheck, http.MethodGet, http.MethodHead, http.MethodPost, http.MethodOptions))
	mux.HandleFunc("/health", allowMethods(handleHealth, http.MethodGet, http.MethodHead))
	mux.HandleFunc("/config", allowMethods(handleConfig, http.MethodGet, http.MethodHead))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "Endpoint bulunamadı")
	})
	return mux
}

func main() {
	// --version flag check
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Printf("btk-sorgu %s (commit: %s, built: %s)\n", version, commit, buildDate)
		return
	}

	// Load configuration
	if err := config.loadConfig(); err != nil {
		log.Printf("[WARN] Konfigürasyon yükleme hatası: %v", err)
	}

	// Start the file watcher for hot-reload
	go watchConfigFile()

	// Port (read only at startup, does not support hot-reload)
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:        ":" + port,
		Handler:     newMux(),
		ReadTimeout: 10 * time.Second,
		// Worst case is 2 DNS servers x 5s = 10s; leave margin for encoding and network write
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	log.Println("[INFO] BTK Engel Kontrol API başlatıldı")
	log.Printf("[INFO] Dinleniyor: http://localhost:%s", port) // #nosec G706 -- port is operator-controlled config from the PORT env var, not client input
	log.Println("[INFO] Endpoint: GET /check?domain=example.com")
	log.Println("[INFO] Hot-reload: .env dosyası değişikliklerini otomatik algılar")
	log.Printf("[INFO] Konfigürasyon:")
	log.Printf("   DNS Servers: %v", config.GetDNSServers())
	log.Printf("   Blocked IPs: %v", config.GetBlockedIPs())
	log.Printf("   Server Location: %s", config.GetServerLocation())

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		log.Fatalf("Sunucu başlatılamadı: %v", err)
	}
	if err := serve(server, listener, stop); err != nil {
		log.Fatalf("Sunucu hatası: %v", err)
	}
}

// serve handles requests on listener until stop receives a signal, then returns
// after the in-flight requests finish or the 30-second shutdown deadline passes.
func serve(server *http.Server, listener net.Listener, stop <-chan os.Signal) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return err
	case <-stop:
	}

	log.Println("[INFO] Kapatma sinyali alındı, graceful shutdown başlatılıyor...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Serve returns as soon as Shutdown starts, so the wait for in-flight requests is here
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("[WARN] Graceful shutdown hatası: %v", err)
		return nil
	}
	log.Println("[INFO] Sunucu başarıyla kapatıldı")
	return nil
}
