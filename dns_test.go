package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// fakeAnswer describes how the fake DNS server replies to one question
type fakeAnswer struct {
	ips         []string         // addresses; only those of the asked family are sent
	cname       string           // CNAME record placed before the addresses
	rcode       dnsmessage.RCode // zero is success
	truncateUDP bool             // send an empty truncated reply over UDP
	spoofFirst  bool             // send garbage and a reply with a wrong ID before the real reply
	silent      bool             // send nothing
}

// fakeDNS is a DNS server on 127.0.0.1 that listens on UDP and TCP
type fakeDNS struct {
	t       *testing.T
	addr    string
	respond func(q dnsmessage.Question) fakeAnswer

	mu      sync.Mutex
	queries []string
}

// startFakeDNS starts a fake DNS server that stops when the test ends
func startFakeDNS(t *testing.T, respond func(q dnsmessage.Question) fakeAnswer) *fakeDNS {
	t.Helper()
	listener, packetConn := listenSamePort(t)
	server := &fakeDNS{t: t, addr: listener.Addr().String(), respond: respond}

	var wg sync.WaitGroup
	wg.Go(func() { server.serveUDP(packetConn) })
	wg.Go(func() { server.serveTCP(listener) })
	t.Cleanup(func() {
		if err := errors.Join(listener.Close(), packetConn.Close()); err != nil {
			t.Errorf("close fake DNS: %v", err)
		}
		wg.Wait()
	})
	return server
}

// listenSamePort opens a TCP and a UDP socket on the same free port
func listenSamePort(t *testing.T) (net.Listener, net.PacketConn) {
	t.Helper()
	var lastErr error
	for range 10 {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen tcp: %v", err)
		}
		packetConn, err := net.ListenPacket("udp", listener.Addr().String())
		if err == nil {
			return listener, packetConn
		}
		lastErr = errors.Join(err, listener.Close())
	}
	t.Fatalf("no port is free for both TCP and UDP: %v", lastErr)
	return nil, nil
}

// asked returns the recorded questions as "network name type"
func (f *fakeDNS) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.queries)
}

// reportUnlessClosed fails the test for every socket error except the one Close causes
func (f *fakeDNS) reportUnlessClosed(err error) {
	if !errors.Is(err, net.ErrClosed) {
		f.t.Errorf("fake DNS: %v", err)
	}
}

func (f *fakeDNS) serveUDP(conn net.PacketConn) {
	buf := make([]byte, 4096)
	for {
		n, client, err := conn.ReadFrom(buf)
		if err != nil {
			f.reportUnlessClosed(err)
			return
		}
		for _, reply := range f.replies("udp", buf[:n]) {
			if _, err := conn.WriteTo(reply, client); err != nil {
				f.reportUnlessClosed(err)
				return
			}
		}
	}
}

func (f *fakeDNS) serveTCP(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			f.reportUnlessClosed(err)
			return
		}
		if err := errors.Join(f.answerTCP(conn), conn.Close()); err != nil {
			f.t.Errorf("fake DNS over TCP: %v", err)
		}
	}
}

func (f *fakeDNS) answerTCP(conn net.Conn) error {
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return err
	}
	query := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, query); err != nil {
		return err
	}
	for _, reply := range f.replies("tcp", query) {
		framed := binary.BigEndian.AppendUint16(nil, uint16(len(reply)))
		if _, err := conn.Write(append(framed, reply...)); err != nil {
			return err
		}
	}
	return nil
}

// replies records the question and returns the packets to send back
func (f *fakeDNS) replies(network string, query []byte) [][]byte {
	var request dnsmessage.Message
	if err := request.Unpack(query); err != nil {
		f.t.Errorf("fake DNS got a malformed query: %v", err)
		return nil
	}
	question := request.Questions[0]
	f.mu.Lock()
	f.queries = append(f.queries, network+" "+question.Name.String()+" "+question.Type.String())
	f.mu.Unlock()

	answer := f.respond(question)
	if answer.silent {
		return nil
	}
	if network == "udp" && answer.truncateUDP {
		return [][]byte{f.pack(request, fakeAnswer{}, true)}
	}
	reply := f.pack(request, answer, false)
	if !answer.spoofFirst {
		return [][]byte{reply}
	}
	spoofed := request
	spoofed.ID++
	return [][]byte{[]byte("garbage"), f.pack(spoofed, fakeAnswer{ips: []string{"203.0.113.66"}}, false), reply}
}

func (f *fakeDNS) pack(request dnsmessage.Message, answer fakeAnswer, truncated bool) []byte {
	question := request.Questions[0]
	reply := dnsmessage.Message{
		ID: request.ID, Response: true, RecursionAvailable: true,
		RCode: answer.rcode, Truncated: truncated,
		Questions: request.Questions,
	}
	header := dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: 60}
	if answer.cname != "" {
		target := dnsmessage.MustNewName(answer.cname)
		reply.Answers = append(reply.Answers, dnsmessage.Resource{Header: header, Body: &dnsmessage.CNAMEResource{CNAME: target}})
		header.Name = target
	}
	for _, ip := range answer.ips {
		addr := netip.MustParseAddr(ip)
		switch {
		case addr.Is4() && question.Type == dnsmessage.TypeA:
			reply.Answers = append(reply.Answers, dnsmessage.Resource{Header: header, Body: &dnsmessage.AResource{A: addr.As4()}})
		case addr.Is6() && question.Type == dnsmessage.TypeAAAA:
			reply.Answers = append(reply.Answers, dnsmessage.Resource{Header: header, Body: &dnsmessage.AAAAResource{AAAA: addr.As16()}})
		}
	}
	packed, err := reply.Pack()
	if err != nil {
		f.t.Errorf("fake DNS pack: %v", err)
	}
	return packed
}

// always returns a responder that gives the same answer to every question
func always(answer fakeAnswer) func(dnsmessage.Question) fakeAnswer {
	return func(dnsmessage.Question) fakeAnswer { return answer }
}

// useConfig replaces the global configuration for one test
func useConfig(t *testing.T, c *Config) {
	t.Helper()
	previous := config
	config = c
	t.Cleanup(func() { config = previous })
}

// useDNSTimeout replaces the DNS timeout for one test
func useDNSTimeout(t *testing.T, timeout time.Duration) {
	t.Helper()
	previous := dnsTimeout
	dnsTimeout = timeout
	t.Cleanup(func() { dnsTimeout = previous })
}

// mustResolve resolves the domain and compares the addresses in any order
func mustResolve(t *testing.T, domain, server string, want ...string) {
	t.Helper()
	got, err := resolveDNS(domain, server)
	if err != nil {
		t.Fatalf("resolveDNS(%q): %v", domain, err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("resolveDNS(%q) = %v, want %v", domain, got, want)
	}
}

// TestResolveDNSReturnsBothFamilies verifies A and AAAA addresses are returned behind a CNAME
func TestResolveDNSReturnsBothFamilies(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{cname: "cdn.example.net.", ips: []string{"192.0.2.1", "192.0.2.2", "2001:db8::1"}}))
	mustResolve(t, "example.com", server.addr, "192.0.2.1", "192.0.2.2", "2001:db8::1")
}

// TestResolveDNSIgnoresHostsFile verifies a name in the hosts file is still asked from the DNS server
func TestResolveDNSIgnoresHostsFile(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.7"}}))
	mustResolve(t, "localhost", server.addr, "192.0.2.7")
}

// TestResolveDNSRetriesTruncatedReplyOverTCP verifies a truncated UDP reply is asked again over TCP
func TestResolveDNSRetriesTruncatedReplyOverTCP(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.10"}, truncateUDP: true}))
	mustResolve(t, "big.example.com", server.addr, "192.0.2.10")
	if !slices.Contains(server.asked(), "tcp big.example.com. TypeA") {
		t.Errorf("no TCP query was sent: %v", server.asked())
	}
}

// TestResolveDNSIgnoresForgedReply verifies garbage and a reply with a wrong ID are not accepted
func TestResolveDNSIgnoresForgedReply(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}, spoofFirst: true}))
	mustResolve(t, "example.com", server.addr, "192.0.2.1")
}

// TestResolveDNSKeepsAddressesWhenOneFamilyFails verifies an AAAA failure does not hide the A addresses
func TestResolveDNSKeepsAddressesWhenOneFamilyFails(t *testing.T) {
	server := startFakeDNS(t, func(q dnsmessage.Question) fakeAnswer {
		if q.Type == dnsmessage.TypeAAAA {
			return fakeAnswer{rcode: dnsmessage.RCodeServerFailure}
		}
		return fakeAnswer{ips: []string{"192.0.2.1"}}
	})
	mustResolve(t, "example.com", server.addr, "192.0.2.1")
}

// TestResolveDNSTimesOut verifies a silent server ends in an error within the timeout
func TestResolveDNSTimesOut(t *testing.T) {
	useDNSTimeout(t, 100*time.Millisecond)
	server := startFakeDNS(t, always(fakeAnswer{silent: true}))
	start := time.Now()
	if ips, err := resolveDNS("example.com", server.addr); err == nil {
		t.Errorf("resolveDNS = %v, want a timeout error", ips)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("resolveDNS took %v, want about 100ms", elapsed)
	}
}

// TestCheckDomainReportsBlock verifies the block page address marks the domain as blocked
func TestCheckDomainReportsBlock(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"195.175.254.2"}}))
	useConfig(t, &Config{DNSServers: []string{server.addr}, BlockedIPs: []string{"195.175.254.2"}, ServerLocation: "Test"})

	got := checkDomain("https://blocked.example.com/path")
	if !got.Success || !got.IsBlocked || got.BlockedIP != "195.175.254.2" {
		t.Errorf("success=%v is_blocked=%v blocked_ip=%q, want a block", got.Success, got.IsBlocked, got.BlockedIP)
	}
	if got.Domain != "blocked.example.com" || got.DNSServer != server.addr || got.ServerLocation != "Test" {
		t.Errorf("domain=%q dns_server=%q server_location=%q", got.Domain, got.DNSServer, got.ServerLocation)
	}
}

// TestCheckDomainReportsNoBlock verifies another address does not mark the domain as blocked
func TestCheckDomainReportsNoBlock(t *testing.T) {
	server := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}}))
	useConfig(t, &Config{DNSServers: []string{server.addr}, BlockedIPs: []string{"195.175.254.2"}})

	if got := checkDomain("example.com"); !got.Success || got.IsBlocked || got.BlockedIP != "" {
		t.Errorf("success=%v is_blocked=%v blocked_ip=%q, want no block", got.Success, got.IsBlocked, got.BlockedIP)
	}
}

// TestCheckDomainUsesSecondServer verifies a failing first server is followed by the second one
func TestCheckDomainUsesSecondServer(t *testing.T) {
	first := startFakeDNS(t, always(fakeAnswer{rcode: dnsmessage.RCodeServerFailure}))
	second := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}}))
	useConfig(t, &Config{DNSServers: []string{first.addr, second.addr}})

	if got := checkDomain("example.com"); !got.Success || got.DNSServer != second.addr {
		t.Errorf("success=%v dns_server=%q, want the second server %q", got.Success, got.DNSServer, second.addr)
	}
}

// TestCheckDomainKeepsItsConfiguration verifies a reload during the DNS query does not change
// the block list and the location of the running check, and applies to the next one
func TestCheckDomainKeepsItsConfiguration(t *testing.T) {
	useEnvDir(t)
	start := time.Now().Add(-time.Hour)
	writeEnvAt(t, "BTK_BLOCKED_IPS=203.0.113.7\nSERVER_LOCATION=New\n", start.Add(time.Minute))

	var reload sync.Once
	server := startFakeDNS(t, func(dnsmessage.Question) fakeAnswer {
		reload.Do(func() { reloadIfChanged(readableAt(start)) })
		return fakeAnswer{ips: []string{"195.175.254.2"}}
	})
	// The server goroutine reads config, so set the field under the lock instead of replacing config
	config.mu.Lock()
	config.DNSServers = []string{server.addr}
	config.mu.Unlock()

	if got := checkDomain("example.com"); !got.IsBlocked || got.ServerLocation != "Start" {
		t.Errorf("running check: is_blocked=%v location=%q, want true and Start", got.IsBlocked, got.ServerLocation)
	}
	if got := checkDomain("example.com"); got.IsBlocked || got.ServerLocation != "New" {
		t.Errorf("next check: is_blocked=%v location=%q, want false and New", got.IsBlocked, got.ServerLocation)
	}
}

// captureLog collects the log output until the test ends
func captureLog(t *testing.T) *strings.Builder {
	t.Helper()
	var output strings.Builder
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &output
}

// TestCheckDomainLogsEachFailedServer verifies the log names every server that failed exactly
// once, also when a later one answers, and never the server that answered
func TestCheckDomainLogsEachFailedServer(t *testing.T) {
	refused := startFakeDNS(t, always(fakeAnswer{rcode: dnsmessage.RCodeRefused}))
	broken := startFakeDNS(t, always(fakeAnswer{rcode: dnsmessage.RCodeServerFailure}))
	working := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}}))

	for _, last := range []struct {
		server *fakeDNS
		fails  bool
	}{{working, false}, {broken, true}} {
		useConfig(t, &Config{DNSServers: []string{refused.addr, last.server.addr}})
		output := captureLog(t)
		if got := checkDomain("example.com"); got.Success == last.fails {
			t.Fatalf("success = %v, want %v", got.Success, !last.fails)
		}
		want := []string{refused.addr}
		if last.fails {
			want = append(want, last.server.addr)
		}
		// A record can hold two lines, because the A and the AAAA query fail separately
		records := strings.Split(output.String(), "[WARN]")[1:]
		if len(records) != len(want) {
			t.Fatalf("log = %q, want one record for each of %v", output, want)
		}
		for i, addr := range want {
			if !strings.Contains(records[i], addr) {
				t.Errorf("log record %q does not name %s", records[i], addr)
			}
		}
	}
}

// TestHandleCheckSuccess verifies a completed check returns HTTP 200, a POST body names the
// domain, and the query parameter wins over the body
func TestHandleCheckSuccess(t *testing.T) {
	server := startFakeDNS(t, func(q dnsmessage.Question) fakeAnswer {
		if q.Name.String() == "blocked.example.com." {
			return fakeAnswer{ips: []string{"195.175.254.2"}}
		}
		return fakeAnswer{ips: []string{"192.0.2.1"}}
	})
	useConfig(t, &Config{DNSServers: []string{server.addr}, BlockedIPs: []string{"195.175.254.2"}})

	cases := []struct {
		method, target, body, domain string
		blocked                      bool
	}{
		{http.MethodGet, "/check?domain=open.example.com", "", "open.example.com", false},
		{http.MethodGet, "/check?domain=blocked.example.com", "", "blocked.example.com", true},
		{http.MethodPost, "/check", `{"domain": "blocked.example.com"}`, "blocked.example.com", true},
		{http.MethodPost, "/check?domain=open.example.com", `{"domain": "blocked.example.com"}`, "open.example.com", false},
		{http.MethodPost, "/check?domain=open.example.com", "{", "open.example.com", false},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		handleCheck(rec, httptest.NewRequest(c.method, c.target, strings.NewReader(c.body)))
		var resp DNSResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("%s %s: %v", c.method, c.target, err)
		}
		if rec.Code != http.StatusOK || !resp.Success || resp.Domain != c.domain || resp.IsBlocked != c.blocked {
			t.Errorf("%s %s %s = %d %+v, want 200 with domain %s and is_blocked %v",
				c.method, c.target, c.body, rec.Code, resp, c.domain, c.blocked)
		}
	}
}

// TestCheckErrorCodes verifies each failure keeps HTTP 400 and names its cause in error_code
func TestCheckErrorCodes(t *testing.T) {
	server := startFakeDNS(t, func(q dnsmessage.Question) fakeAnswer {
		switch q.Name.String() {
		case "missing.example.com.":
			return fakeAnswer{rcode: dnsmessage.RCodeNameError}
		case "empty.example.com.":
			return fakeAnswer{}
		default:
			return fakeAnswer{rcode: dnsmessage.RCodeRefused}
		}
	})
	useConfig(t, &Config{DNSServers: []string{server.addr}})

	cases := []struct{ method, target, body, want string }{
		{http.MethodGet, "/check", "", "domain_required"},
		{http.MethodGet, "/check?domain=not_valid", "", "invalid_domain"},
		{http.MethodPost, "/check", "{", "invalid_json"},
		{http.MethodGet, "/check?domain=missing.example.com", "", "domain_not_found"},
		{http.MethodGet, "/check?domain=empty.example.com", "", "domain_not_found"},
		{http.MethodGet, "/check?domain=refused.example.com", "", "dns_unreachable"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		handleCheck(rec, httptest.NewRequest(c.method, c.target, strings.NewReader(c.body)))
		var body map[string]any
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("%s %s: %v", c.method, c.target, err)
		}
		if rec.Code != http.StatusBadRequest || body["error_code"] != c.want || body["success"] != false {
			t.Errorf("%s %s = %d %v, want 400 with error_code %q", c.method, c.target, rec.Code, body, c.want)
		}
	}
}

// TestCheckDomainStopsAtMissingDomain verifies a "no such domain" answer is final:
// no other name and no other server is asked, because the first server has answered
func TestCheckDomainStopsAtMissingDomain(t *testing.T) {
	first := startFakeDNS(t, always(fakeAnswer{rcode: dnsmessage.RCodeNameError}))
	second := startFakeDNS(t, always(fakeAnswer{ips: []string{"192.0.2.1"}}))
	useConfig(t, &Config{DNSServers: []string{first.addr, second.addr}})

	if got := checkDomain("missing.example.com"); got.Success || len(got.ResolvedIPs) != 0 {
		t.Errorf("success=%v resolved_ips=%v, want a failure without addresses", got.Success, got.ResolvedIPs)
	}
	for _, query := range first.asked() {
		if !strings.Contains(query, " missing.example.com. ") {
			t.Errorf("another name was asked: %q", query)
		}
	}
	if asked := second.asked(); len(asked) != 0 {
		t.Errorf("the second server was asked after a final answer: %v", asked)
	}
}
