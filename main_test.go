package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCleanDomain verifies protocol and path stripping while preserving www
func TestCleanDomain(t *testing.T) {
	cases := map[string]string{
		"example.com":                  "example.com",
		"https://example.com":          "example.com",
		"http://example.com":           "example.com",
		"www.example.com":              "www.example.com",
		"https://www.example.com/":     "www.example.com",
		"HTTPS://WWW.Example.com":      "WWW.Example.com",
		"WwW.test.org":                 "WwW.test.org",
		"http://discord.com/path":      "discord.com",
		"  spaced.com  ":               "spaced.com",
		"blog.example.com":             "blog.example.com",
		"https://api.v2.example.com/x": "api.v2.example.com",
		"www.sub.example.com":          "www.sub.example.com",
		"https://example.com?x=1":      "example.com",
		"example.com#top":              "example.com",
		"example.com/a?b=/c#d":         "example.com",
		"example.com.":                 "example.com",
		"https://example.com./path":    "example.com",
		"example.com..":                "example.com.",
		"example.com:8443":             "example.com:8443",
	}
	for in, want := range cases {
		if got := cleanDomain(in); got != want {
			t.Errorf("cleanDomain(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCleanDomainConvertsToPunycode verifies internationalized names against the values of
// the WHATWG URL implementation in Node.js, whose rules browsers share
func TestCleanDomainConvertsToPunycode(t *testing.T) {
	cases := map[string]string{
		"çiğköfte.com":                 "xn--ikfte-xra1iso.com",
		"https://www.münchen.de/a?b=ç": "www.xn--mnchen-3ya.de",
		"пример.рф":                    "xn--e1afmkfd.xn--p1ai",
		"faß.de":                       "xn--fa-hia.de",
		"c\u0327ay.com":                "xn--ay-3ia.com",
		"ornek\u3002com":               "ornek.com",
		// ASCII names stay as they are, also with hyphens the conversion would reject
		"r3---sn-abc.example.com": "r3---sn-abc.example.com",
	}
	for input, want := range cases {
		got := cleanDomain(input)
		if got != want || !isValidDomain(got) {
			t.Errorf("cleanDomain(%q) = %q (valid %v), want valid %q", input, got, isValidDomain(got), want)
		}
	}
}

// TestInvalidUnicodeDomainIsRejected verifies hostile non-ASCII input never becomes a valid name
func TestInvalidUnicodeDomainIsRejected(t *testing.T) {
	invalid := []string{"ç", "çay.c\xffm", "ç y.com", "çay.com\r\n[WARN]", "ç_ay.com", "çay.com\uff0fpath", "çay\u200d.com", strings.Repeat("ç", 64) + ".com", strings.Repeat("ç", 200000) + ".com"}
	start := time.Now()
	for _, d := range invalid {
		if cleaned := cleanDomain(d); isValidDomain(cleaned) {
			t.Errorf("%.40q was accepted as %q", d, cleaned)
		}
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("rejecting took %v, an oversized name must not be converted", elapsed)
	}
}

// TestIsValidDomain verifies RFC 1035 format and length limit
func TestIsValidDomain(t *testing.T) {
	valid := []string{"example.com", "a.io", "sub.example.co.uk", "xn--nxasmq6b.com", "blog.example.com", "api.v2.example.com", "a.b.c.d.example.com", "cdn-1.assets.example.io", "example.xn--p1ai", "example.XN--P1AI", "example.xn--vermgensberatung-pwb", "example.xn--" + strings.Repeat("a", 59)}
	for _, d := range valid {
		if !isValidDomain(d) {
			t.Errorf("isValidDomain(%q) = false, want true", d)
		}
	}
	invalid := []string{"", "no-tld", "-bad.com", "bad-.com", "exa mple.com", "example", strings.Repeat("a", 254) + ".com", "192.0.2.1", "example.123", "example.c-m", "example.xn--", "example.xn--a-", "example.xn--" + strings.Repeat("a", 60), "example." + strings.Repeat("a", 64)}
	for _, d := range invalid {
		if isValidDomain(d) {
			t.Errorf("isValidDomain(%q) = true, want false", d)
		}
	}
}

// TestCheckIfBlocked verifies blocked IP matching
func TestCheckIfBlocked(t *testing.T) {
	blocked := []string{"195.175.254.2", "2a01:358:4014:a00::3"}

	if ok, ip := checkIfBlocked([]string{"1.2.3.4", "195.175.254.2"}, blocked); !ok || ip != "195.175.254.2" {
		t.Errorf("beklenen (true, 195.175.254.2), gelen (%v, %q)", ok, ip)
	}
	if ok, ip := checkIfBlocked([]string{"2a01:358:4014:a00::3"}, blocked); !ok || ip != "2a01:358:4014:a00::3" {
		t.Errorf("IPv6 engel eşleşmedi: (%v, %q)", ok, ip)
	}
	if ok, _ := checkIfBlocked([]string{"8.8.8.8", "1.1.1.1"}, blocked); ok {
		t.Error("engelsiz IP listesi engelli döndü")
	}
	if ok, _ := checkIfBlocked(nil, blocked); ok {
		t.Error("boş IP listesi engelli döndü")
	}
}

// TestParseCommaSeparated verifies whitespace trimming and empty-item skipping
func TestParseCommaSeparated(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"a,b,c", []string{"a", "b", "c"}},
		{" a , b ,c ", []string{"a", "b", "c"}},
		{"a,,b", []string{"a", "b"}},
		{"single", []string{"single"}},
		{"", nil},
		{"  ", nil},
		{"x, ,y,", []string{"x", "y"}},
	}
	for _, c := range cases {
		got := parseCommaSeparated(c.in)
		if len(got) != len(c.want) {
			t.Errorf("parseCommaSeparated(%q) = %v, want %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("parseCommaSeparated(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

// TestConfigGettersReturnCopy verifies getters return a defensive copy
func TestConfigGettersReturnCopy(t *testing.T) {
	c := &Config{
		DNSServers:     []string{"1.1.1.1:53"},
		BlockedIPs:     []string{"9.9.9.9"},
		ServerLocation: "TestLoc",
	}
	got := c.GetDNSServers()
	got[0] = "değiştirildi"
	if c.GetDNSServers()[0] != "1.1.1.1:53" {
		t.Error("GetDNSServers iç slice'ı sızdırdı, savunmacı kopya değil")
	}
	blocked := c.GetBlockedIPs()
	blocked[0] = "değiştirildi"
	if c.GetBlockedIPs()[0] != "9.9.9.9" {
		t.Error("GetBlockedIPs iç slice'ı sızdırdı, savunmacı kopya değil")
	}
	if c.GetServerLocation() != "TestLoc" {
		t.Error("GetServerLocation yanlış değer döndürdü")
	}
}

// TestLoadConfigPortNormalization verifies DNS port appending and IPv6 bracketing
func TestLoadConfigPortNormalization(t *testing.T) {
	// No .env in the working directory: a missing file is valid configuration
	t.Chdir(t.TempDir())
	t.Setenv("BTK_DNS_SERVERS", "8.8.8.8, 9.9.9.9:5353, 2001:4860:4860::8888")
	t.Setenv("BTK_BLOCKED_IPS", "9.9.9.9")
	t.Setenv("SERVER_LOCATION", "Test Region")

	c := &Config{}
	if err := c.loadConfig(); err != nil {
		t.Fatalf("loadConfig hata döndürdü: %v", err)
	}

	servers := c.GetDNSServers()
	want := []string{"8.8.8.8:53", "9.9.9.9:5353", "[2001:4860:4860::8888]:53"}
	if len(servers) != len(want) {
		t.Fatalf("DNS sunucu sayısı = %d, want %d (%v)", len(servers), len(want), servers)
	}
	for i := range want {
		if servers[i] != want[i] {
			t.Errorf("DNS[%d] = %q, want %q", i, servers[i], want[i])
		}
	}
	if loc := c.GetServerLocation(); loc != "Test_Region" {
		t.Errorf("SERVER_LOCATION boşluk normalize edilmedi: %q, want Test_Region", loc)
	}
}

// loadFromEnv loads a configuration from process environment values without a .env file
func loadFromEnv(t *testing.T, c *Config, dnsServers, blockedIPs string) error {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("BTK_DNS_SERVERS", dnsServers)
	t.Setenv("BTK_BLOCKED_IPS", blockedIPs)
	t.Setenv("SERVER_LOCATION", "")
	return c.loadConfig()
}

// TestLoadConfigSkipsInvalidValues verifies invalid values are reported by name and the valid ones apply
func TestLoadConfigSkipsInvalidValues(t *testing.T) {
	c := &Config{}
	err := loadFromEnv(t, c,
		"8.8.8.8:0, 8.8.8.8:70000, 195.175.39, bad host, [::1, 8.8.4.4, dns.example.com:5353",
		"not-an-ip, 195.175.254, 195.175.254.2")
	if err == nil {
		t.Fatal("loadConfig returned nil for invalid values")
	}
	for _, invalid := range []string{"8.8.8.8:0", "8.8.8.8:70000", `"195.175.39"`, "bad host", `"[::1"`, "not-an-ip", `"195.175.254"`} {
		if !strings.Contains(err.Error(), invalid) {
			t.Errorf("the error does not name %s: %v", invalid, err)
		}
	}
	if got, want := c.GetDNSServers(), []string{"8.8.4.4:53", "dns.example.com:5353"}; !slices.Equal(got, want) {
		t.Errorf("DNS servers = %v, want %v", got, want)
	}
	if got, want := c.GetBlockedIPs(), []string{"195.175.254.2"}; !slices.Equal(got, want) {
		t.Errorf("blocked IPs = %v, want %v", got, want)
	}
}

// TestLoadConfigKeepsListWithoutValidValue verifies a list of only invalid values changes nothing
func TestLoadConfigKeepsListWithoutValidValue(t *testing.T) {
	c := &Config{DNSServers: []string{"9.9.9.9:53"}, BlockedIPs: []string{"195.175.254.2"}}
	if err := loadFromEnv(t, c, "8.8.8.8:0", "not-an-ip"); err == nil {
		t.Fatal("loadConfig returned nil for invalid values")
	}
	if got := c.GetDNSServers(); !slices.Equal(got, []string{"9.9.9.9:53"}) {
		t.Errorf("DNS servers changed: %v", got)
	}
	if got := c.GetBlockedIPs(); !slices.Equal(got, []string{"195.175.254.2"}) {
		t.Errorf("blocked IPs changed: %v", got)
	}
}

// TestLoadConfigNormalizesIPv6 verifies bracketed DNS addresses and every IPv6 spelling of a block address work
func TestLoadConfigNormalizesIPv6(t *testing.T) {
	c := &Config{}
	if err := loadFromEnv(t, c, "[2001:db8::1], [2001:db8::2]:5353", "2A01:0358:4014:0A00:0:0:0:3"); err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if got, want := c.GetDNSServers(), []string{"[2001:db8::1]:53", "[2001:db8::2]:5353"}; !slices.Equal(got, want) {
		t.Errorf("DNS servers = %v, want %v", got, want)
	}
	if blocked, ip := checkIfBlocked([]string{"2a01:358:4014:a00::3"}, c.GetBlockedIPs()); !blocked {
		t.Errorf("the long upper-case block address did not match: %q in %v", ip, c.GetBlockedIPs())
	}
}

// writeMalformedEnv writes a .env that godotenv cannot parse into a new working directory
func writeMalformedEnv(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("BTK_DNS_SERVERS=\"1.1.1.1\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
}

// TestLoadConfigMalformedEnvKeepsConfig verifies a broken .env is reported and changes nothing
func TestLoadConfigMalformedEnvKeepsConfig(t *testing.T) {
	writeMalformedEnv(t)
	t.Setenv("BTK_DNS_SERVERS", "")
	t.Setenv("BTK_BLOCKED_IPS", "")
	t.Setenv("SERVER_LOCATION", "")

	c := &Config{
		DNSServers:     []string{"1.1.1.1:53"},
		BlockedIPs:     []string{"9.9.9.9"},
		ServerLocation: "Kept",
	}
	if err := c.loadConfig(); err == nil {
		t.Fatal("loadConfig returned nil for a malformed .env")
	}
	if got := c.GetDNSServers(); !slices.Equal(got, []string{"1.1.1.1:53"}) {
		t.Errorf("DNS servers changed after a failed load: %v", got)
	}
	if got := c.GetBlockedIPs(); !slices.Equal(got, []string{"9.9.9.9"}) {
		t.Errorf("blocked IPs changed after a failed load: %v", got)
	}
	if got := c.GetServerLocation(); got != "Kept" {
		t.Errorf("server location changed after a failed load: %q", got)
	}
}

// TestLoadConfigMalformedEnvAppliesProcessEnv verifies process env values still apply when .env is broken
func TestLoadConfigMalformedEnvAppliesProcessEnv(t *testing.T) {
	writeMalformedEnv(t)
	t.Setenv("BTK_DNS_SERVERS", "8.8.8.8")
	t.Setenv("BTK_BLOCKED_IPS", "9.9.9.9")
	t.Setenv("SERVER_LOCATION", "Env Region")

	c := &Config{}
	if err := c.loadConfig(); err == nil {
		t.Fatal("loadConfig returned nil for a malformed .env")
	}
	if got := c.GetDNSServers(); !slices.Equal(got, []string{"8.8.8.8:53"}) {
		t.Errorf("DNS servers = %v, want [8.8.8.8:53]", got)
	}
	if got := c.GetServerLocation(); got != "Env_Region" {
		t.Errorf("server location = %q, want Env_Region", got)
	}
}

// TestHandleCheckEmptyDomain verifies an empty domain returns HTTP 400
func TestHandleCheckEmptyDomain(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/check", nil)
	rec := httptest.NewRecorder()
	handleCheck(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("boş domain kodu = %d, want 400", rec.Code)
	}
	var resp DNSResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("response decode hatası: %v", err)
	}
	if resp.Success {
		t.Error("boş domain success:true döndü")
	}
}

// TestHandleCheckInvalidDomain verifies an invalid format returns HTTP 400 (no DNS call)
func TestHandleCheckInvalidDomain(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/check?domain=not_a_valid_domain", nil)
	rec := httptest.NewRecorder()
	handleCheck(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("geçersiz domain kodu = %d, want 400", rec.Code)
	}
}

// TestHandleCheckOptionsCORS verifies OPTIONS preflight returns 200 with CORS headers
func TestHandleCheckOptionsCORS(t *testing.T) {
	req := httptest.NewRequest(http.MethodOptions, "/check", nil)
	rec := httptest.NewRecorder()
	handleCheck(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("OPTIONS kodu = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("CORS origin = %q, want *", got)
	}
}

// TestHandleCheckOversizedBody verifies a POST body above 1024 bytes is rejected and one of
// exactly 1024 bytes is not. The domain is valid, so only the size can cause the rejection.
func TestHandleCheckOversizedBody(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}}))
	useConfig(t, &Config{DNSServers: []string{server.addr}})
	post := func(size int) (int, string) {
		t.Helper()
		start, end := `{"domain":"example.com"`, `}`
		body := start + strings.Repeat(" ", size-len(start)-len(end)) + end
		rec := httptest.NewRecorder()
		handleCheck(rec, httptest.NewRequest(http.MethodPost, "/check", strings.NewReader(body)))
		var resp DNSResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode the response: %v", err)
		}
		return rec.Code, resp.ErrorCode
	}

	if code, errorCode := post(1025); code != http.StatusBadRequest || errorCode != "invalid_json" {
		t.Errorf("1025 bytes = %d %q, want 400 invalid_json", code, errorCode)
	}
	if asked := server.asked(); len(asked) != 0 {
		t.Errorf("a rejected body caused DNS queries: %v", asked)
	}
	if code, errorCode := post(1024); code != http.StatusOK {
		t.Errorf("1024 bytes = %d %q, want 200", code, errorCode)
	}
}

// TestHandleCheckBodyErrors verifies a bad POST body gives a message without Go internals,
// and a too large body is not reported as a JSON format error
func TestHandleCheckBodyErrors(t *testing.T) {
	message := func(body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handleCheck(rec, httptest.NewRequest(http.MethodPost, "/check", strings.NewReader(body)))
		var resp DNSResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode the response: %v", err)
		}
		if rec.Code != http.StatusBadRequest || resp.Success || resp.ErrorCode != "invalid_json" {
			t.Errorf("%.20q = %d %+v, want 400 with error_code invalid_json", body, rec.Code, resp)
		}
		return resp.Error
	}

	malformed := message("{")
	for _, body := range []string{"", `["example.com"]`, `{"domain": 5}`} {
		if got := message(body); got != malformed {
			t.Errorf("message for %q = %q, want the fixed message %q", body, got, malformed)
		}
	}
	if got := message(`{"domain":"example.com"` + strings.Repeat(" ", 1024) + `}`); got == malformed || !strings.Contains(got, "1024") {
		t.Errorf("message for a too large body = %q, want one that names the 1024 byte limit", got)
	}
}

// TestHandleHealth verifies /health returns a healthy status
func TestHandleHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handleHealth(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("health kodu = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("health decode hatası: %v", err)
	}
	if body["status"] != "healthy" {
		t.Errorf("health status = %v, want healthy", body["status"])
	}
}

// TestHandleConfig verifies /config returns the active configuration
func TestHandleConfig(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/config", nil)
	rec := httptest.NewRecorder()
	handleConfig(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("config kodu = %d, want 200", rec.Code)
	}
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("config decode hatası: %v", err)
	}
	if _, ok := body["dns_servers"]; !ok {
		t.Error("config yanıtında dns_servers alanı yok")
	}
}

// writeEnvAt writes the .env file of the working directory with the given modification time
func writeEnvAt(t *testing.T, content string, modTime time.Time) {
	t.Helper()
	if err := os.WriteFile(".env", []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.Chtimes(".env", modTime, modTime); err != nil {
		t.Fatalf("set .env time: %v", err)
	}
}

// useEnvDir runs the test in an empty working directory with a known configuration
func useEnvDir(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	// Setenv restores the values that godotenv.Overload writes into the process environment
	for _, name := range []string{"BTK_DNS_SERVERS", "BTK_BLOCKED_IPS", "SERVER_LOCATION"} {
		t.Setenv(name, "")
	}
	useConfig(t, &Config{DNSServers: []string{"9.9.9.9:53"}, BlockedIPs: []string{"195.175.254.2"}, ServerLocation: "Start"})
}

// TestReloadAppliesRestoredBackup verifies a .env file replaced by an older one is applied
func TestReloadAppliesRestoredBackup(t *testing.T) {
	useEnvDir(t)
	current := time.Now().Truncate(time.Second)
	backup := current.Add(-24 * time.Hour)

	writeEnvAt(t, "SERVER_LOCATION=Backup\n", backup)
	if got := reloadIfChanged(readableAt(current)); got != readableAt(backup) {
		t.Errorf("returned state = %+v, want %+v", got, readableAt(backup))
	}
	if got := config.GetServerLocation(); got != "Backup" {
		t.Errorf("location = %q, want Backup", got)
	}
}

// readableAt returns the state of a readable .env file with the given modification time
func readableAt(modTime time.Time) envState {
	return envState{modTime: modTime.UnixNano(), readable: true}
}

// TestReloadAfterPermissionFix verifies an unreadable .env file is reported once and applied
// after chmod, which does not change the modification time
func TestReloadAfterPermissionFix(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	useEnvDir(t)
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeEnvAt(t, "SERVER_LOCATION=New\n", first.Add(time.Minute))
	chmod := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(".env", mode); err != nil {
			t.Fatalf("chmod .env: %v", err)
		}
	}

	chmod(0)
	output := captureLog(t)
	state := readableAt(first)
	for range 3 {
		state = reloadIfChanged(state)
	}
	if got := config.GetServerLocation(); got != "Start" {
		t.Errorf("location = %q while .env is unreadable, want Start", got)
	}
	if got := strings.Count(output.String(), "[WARN]"); got != 1 {
		t.Errorf("%d warnings for three checks, want 1: %q", got, output)
	}

	chmod(0o600)
	state = reloadIfChanged(state)
	if got := config.GetServerLocation(); got != "New" {
		t.Errorf("location = %q after chmod, want New", got)
	}
	if again := reloadIfChanged(state); again != state {
		t.Errorf("an unchanged file was applied again: %+v, then %+v", state, again)
	}
}

// TestReloadIfChanged verifies a newer .env file is applied once and an unchanged or missing one is not read
func TestReloadIfChanged(t *testing.T) {
	useEnvDir(t)
	firstTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	first := readableAt(firstTime)

	if got := reloadIfChanged(first); got != first || config.GetServerLocation() != "Start" {
		t.Errorf("missing .env: state %+v, location %q", got, config.GetServerLocation())
	}

	writeEnvAt(t, "SERVER_LOCATION=Old\n", firstTime)
	if got := reloadIfChanged(first); got != first || config.GetServerLocation() != "Start" {
		t.Errorf("unchanged .env was applied: state %+v, location %q", got, config.GetServerLocation())
	}

	secondTime := firstTime.Add(time.Minute)
	writeEnvAt(t, "SERVER_LOCATION=New\nBTK_DNS_SERVERS=8.8.8.8\n", secondTime)
	if got := reloadIfChanged(first); got != readableAt(secondTime) {
		t.Errorf("returned state = %+v, want %+v", got, readableAt(secondTime))
	}
	if got := config.GetServerLocation(); got != "New" {
		t.Errorf("location = %q, want New", got)
	}
	if got := config.GetDNSServers(); !slices.Equal(got, []string{"8.8.8.8:53"}) {
		t.Errorf("DNS servers = %v, want [8.8.8.8:53]", got)
	}
}

// TestHotReloadFieldFollowsEnvFile verifies hot_reload is true only while a .env file exists
func TestHotReloadFieldFollowsEnvFile(t *testing.T) {
	t.Chdir(t.TempDir())
	hotReload := func() any {
		var body map[string]any
		if err := json.NewDecoder(request(http.MethodGet, "/config").Body).Decode(&body); err != nil {
			t.Fatalf("decode /config: %v", err)
		}
		return body["hot_reload"]
	}
	if got := hotReload(); got != false {
		t.Errorf("hot_reload without .env = %v, want false", got)
	}
	if err := os.WriteFile(".env", []byte("SERVER_LOCATION=Test\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if got := hotReload(); got != true {
		t.Errorf("hot_reload with .env = %v, want true", got)
	}
}

// request sends one request through the registered routes
func request(method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// TestRoutesAllowDocumentedMethods verifies the documented methods and HEAD reach their endpoint
func TestRoutesAllowDocumentedMethods(t *testing.T) {
	cases := []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/", http.StatusOK},
		{http.MethodHead, "/", http.StatusOK},
		{http.MethodGet, "/health", http.StatusOK},
		{http.MethodHead, "/health", http.StatusOK},
		{http.MethodGet, "/config", http.StatusOK},
		{http.MethodOptions, "/check", http.StatusOK},
		{http.MethodGet, "/check", http.StatusBadRequest},
		{http.MethodPost, "/check", http.StatusBadRequest},
		{http.MethodGet, "/unknown", http.StatusNotFound},
	}
	for _, c := range cases {
		if rec := request(c.method, c.target); rec.Code != c.want {
			t.Errorf("%s %s = %d, want %d", c.method, c.target, rec.Code, c.want)
		}
	}
}

// TestRoutesRejectOtherMethods verifies an unsupported method gets a JSON 405 with an Allow header (RFC 9110)
func TestRoutesRejectOtherMethods(t *testing.T) {
	cases := []struct{ method, target, allow string }{
		{http.MethodPut, "/check?domain=not_valid", "GET, HEAD, POST, OPTIONS"},
		{http.MethodDelete, "/check", "GET, HEAD, POST, OPTIONS"},
		{http.MethodPost, "/health", "GET, HEAD"},
		{http.MethodDelete, "/config", "GET, HEAD"},
		{http.MethodPut, "/", "GET, HEAD"},
	}
	for _, c := range cases {
		rec := request(c.method, c.target)
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != c.allow {
			t.Errorf("%s %s = %d with Allow %q, want 405 with %q", c.method, c.target, rec.Code, rec.Header().Get("Allow"), c.allow)
		}
		var body map[string]any
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || body["error"] == "" {
			t.Errorf("%s %s has no JSON error body: %v %v", c.method, c.target, body, err)
		}
	}
}

// TestServeWaitsForInFlightRequests verifies a stop signal does not cut off a running request
func TestServeWaitsForInFlightRequests(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	shutdown := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusNoContent)
	})}
	server.RegisterOnShutdown(func() { close(shutdown) })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	stop := make(chan os.Signal, 1)
	served := make(chan error, 1)
	go func() { served <- serve(server, listener, stop) }()

	requested := make(chan error, 1)
	go func() { requested <- expectStatus("http://"+listener.Addr().String(), http.StatusNoContent) }()

	<-started
	stop <- syscall.SIGTERM
	<-shutdown

	select {
	case err := <-served:
		t.Errorf("serve returned while a request was running: %v", err)
		served <- err
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	if err := <-requested; err != nil {
		t.Errorf("in-flight request failed: %v", err)
	}
	if err := <-served; err != nil {
		t.Errorf("serve error = %v, want nil", err)
	}
}

// expectStatus sends a GET request and returns an error unless the response has the wanted status
func expectStatus(url string, want int) error {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	if resp.StatusCode != want {
		return errors.Join(fmt.Errorf("status = %d, want %d", resp.StatusCode, want), resp.Body.Close())
	}
	return resp.Body.Close()
}

// TestServeReturnsListenerError verifies a listener failure ends serve without a stop signal
func TestServeReturnsListenerError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if err := serve(&http.Server{}, listener, make(chan os.Signal)); err == nil {
		t.Error("serve error = nil, want a listener error")
	}
}
