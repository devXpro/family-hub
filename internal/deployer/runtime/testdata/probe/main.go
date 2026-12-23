// Command probe is a helper of the runtime's integration tests. It runs inside the test containers, built for
// Linux by the tests:
//
//	probe serve ADDR [--version V] [--health CODE] [--exit-after DURATION]
//	    an HTTP server: GET /healthz answers CODE (200), GET / the version, GET /db checks HUB_DB_URL's database;
//	    GET /ip the address it sees, GET /big?n=N N bytes, GET /cdn-cgi/trace a trace like Cloudflare's
//	probe proxy ADDR
//	    an HTTP CONNECT proxy: the container that stands in for the deployer
//	probe dial HOST:PORT [TIMEOUT]
//	    exits 0 when a TCP connection opens within TIMEOUT (3s), 1 when not
//	probe resolve NAME
//	    exits 0 when NAME resolves
//	probe selfcheck
//	    prints what the process may do: its ids, capabilities, no_new_privs, seccomp, a writable root, an
//	    executable /tmp
//	probe get URL [TIMEOUT]
//	    prints the body of a GET within TIMEOUT (30s); exits 0 on a 200
//	probe size URL [TIMEOUT]
//	    downloads URL within TIMEOUT (30s), prints the bytes it got; exits 0 when that is the whole body
//	probe udp ADDR [SEND_TO WAIT]
//	    prints every UDP datagram that arrives at ADDR; with SEND_TO it first sends "hello" there from that socket
//	    and exits after WAIT
//	probe spoof SRC DST:PORT PAYLOAD
//	    sends one UDP datagram to DST:PORT with the forged IPv4 source SRC, through a raw socket (NET_RAW)
//	probe sniff DST DURATION
//	    a capture of what leaves, as tcpdump's: prints "listening", then every UDP packet to DST (IPv4 or IPv6) an interface
//	    of its network namespace sends during DURATION (a packet socket, NET_RAW), then "sent N"
//	probe hold URL DURATION
//	    GETs URL every 200 ms over one kept-alive connection, never dialing again, and prints "ok" or "fail" for each
package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: probe serve|proxy|dial|resolve|selfcheck ...")
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "serve":
		serve(args)
	case "proxy":
		proxy(args)
	case "dial":
		dial(args)
	case "resolve":
		resolve(args)
	case "selfcheck":
		selfcheck()
	case "get":
		get(args)
	case "udp":
		udp(args)
	case "spoof":
		spoof(args)
	case "sniff":
		sniff(args)
	case "hold":
		hold(args)
	case "size":
		size(args)
	default:
		fail("unknown command " + os.Args[1])
	}
}

func fail(msg string) {
	_, _ = fmt.Fprintln(os.Stderr, "probe:", msg)
	os.Exit(2)
}

func serve(args []string) {
	if len(args) < 1 {
		fail("serve ADDR")
	}
	addr, version, health := args[0], "dev", http.StatusOK
	var exitAfter time.Duration
	for i := 1; i+1 < len(args); i += 2 {
		switch args[i] {
		case "--version":
			version = args[i+1]
		case "--health":
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				fail("--health CODE")
			}
			health = n
		case "--exit-after":
			d, err := time.ParseDuration(args[i+1])
			if err != nil {
				fail("--exit-after DURATION")
			}
			exitAfter = d
		}
	}
	if exitAfter > 0 {
		go func() {
			time.Sleep(exitAfter)
			os.Exit(3)
		}()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(health) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "version "+version) })
	mux.HandleFunc("GET /db", func(w http.ResponseWriter, r *http.Request) {
		if err := checkDB(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, "db ok")
	})
	// What the tunnels' tests ask a target: the address it sees, a large body, and an answer like Cloudflare's trace.
	mux.HandleFunc("GET /ip", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		_, _ = io.WriteString(w, host)
	})
	mux.HandleFunc("GET /big", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		n = min(max(n, 0), 64<<20)
		w.Header().Set("Content-Length", strconv.Itoa(n))
		chunk := make([]byte, 32<<10)
		for n > 0 {
			k := min(n, len(chunk))
			if _, err := w.Write(chunk[:k]); err != nil {
				return
			}
			n -= k
		}
	})
	mux.HandleFunc("GET /cdn-cgi/trace", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		_, _ = fmt.Fprintf(w, "fl=1\nh=probe\nip=%s\nts=0\nvisit_scheme=http\nloc=PL\ncolo=WAW\n", host)
	})
	// The address may appear late, e.g. in a namespace the test sets up after start.
	var ln net.Listener
	for {
		var err error
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	_ = srv.Serve(ln)
}

// checkDB proves what the module's database user may do: create a database, write, index and drop it, but not
// administer users.
func checkDB(ctx context.Context) error {
	file := os.Getenv("HUB_DB_URL_FILE")
	if file == "" {
		return errors.New("no HUB_DB_URL_FILE")
	}
	raw, err := os.ReadFile(file) //nolint:gosec // G304: the test module's own secret
	if err != nil {
		return err
	}
	u, err := url.Parse(strings.TrimSpace(string(raw)))
	if err != nil {
		return errors.New("HUB_DB_URL is not a URL")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if u.Scheme != "mongodb" {
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", u.Host)
		if err != nil {
			return err
		}
		return c.Close()
	}
	client, err := mongo.Connect(options.Client().ApplyURI(u.String()).SetServerSelectionTimeout(15 * time.Second))
	if err != nil {
		return err
	}
	defer func() { _ = client.Disconnect(context.Background()) }()
	db := client.Database("acc_probe")
	if _, err := db.Collection("notes").InsertOne(ctx, bson.M{"text": "hello"}); err != nil {
		return fmt.Errorf("insert: %w", err)
	}
	if _, err := db.Collection("notes").Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "text", Value: 1}}}); err != nil {
		return fmt.Errorf("index: %w", err)
	}
	if err := db.Drop(ctx); err != nil {
		return fmt.Errorf("drop: %w", err)
	}
	err = client.Database("admin").RunCommand(ctx, bson.D{
		{Key: "createUser", Value: "probe"}, {Key: "pwd", Value: "probe-password"}, {Key: "roles", Value: bson.A{"root"}},
	}).Err()
	if err == nil {
		return errors.New("the module's user may create users")
	}
	return nil
}

func proxy(args []string) {
	if len(args) != 1 {
		fail("proxy ADDR")
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
			return
		}
		up, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(r.Context(), "tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			_ = up.Close()
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			_ = up.Close()
			return
		}
		_, _ = rw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
		_ = rw.Flush()
		done := make(chan struct{}, 2)
		go func() {
			_, _ = io.Copy(up, rw)
			if tc, ok := up.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
			done <- struct{}{}
		}()
		go func() {
			_, _ = io.Copy(conn, up)
			done <- struct{}{}
		}()
		<-done
		<-done
		_ = conn.Close()
		_ = up.Close()
	})}
	ln, err := net.Listen("tcp", args[0])
	if err != nil {
		fail(err.Error())
	}
	_ = srv.Serve(ln)
}

func dial(args []string) {
	if len(args) < 1 {
		fail("dial HOST:PORT [TIMEOUT]")
	}
	timeout := 3 * time.Second
	if len(args) > 1 {
		d, err := time.ParseDuration(args[1])
		if err != nil {
			fail("TIMEOUT")
		}
		timeout = d
	}
	c, err := net.DialTimeout("tcp", args[0], timeout)
	if err != nil {
		fmt.Println("blocked:", err)
		os.Exit(1)
	}
	_ = c.Close()
	fmt.Println("open")
}

// get prints the body of a GET and exits 0 on a 200, 1 otherwise.
func get(args []string) {
	if len(args) != 1 && len(args) != 2 {
		fail("get URL [TIMEOUT]")
	}
	timeout := 30 * time.Second
	if len(args) == 2 {
		d, err := time.ParseDuration(args[1])
		if err != nil {
			fail("TIMEOUT")
		}
		timeout = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, args[0], nil)
	if err != nil {
		fail(err.Error())
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	fmt.Print(string(body))
	if resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}

// size downloads URL whole within TIMEOUT (30s), prints how many bytes came, and exits 0 when that is all of them.
func size(args []string) {
	if len(args) != 1 && len(args) != 2 {
		fail("size URL [TIMEOUT]")
	}
	timeout := 30 * time.Second
	if len(args) == 2 {
		d, err := time.ParseDuration(args[1])
		if err != nil {
			fail("TIMEOUT")
		}
		timeout = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, args[0], nil)
	if err != nil {
		fail(err.Error())
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	n, err := io.Copy(io.Discard, resp.Body)
	fmt.Println(n)
	if err != nil || resp.StatusCode != http.StatusOK || n != resp.ContentLength {
		os.Exit(1)
	}
}

// udp prints every datagram that arrives at ADDR, which may appear late (a namespace set up after the start).
func udp(args []string) {
	if len(args) != 1 && len(args) != 3 {
		fail("udp ADDR [SEND_TO WAIT]")
	}
	var pc net.PacketConn
	for {
		var err error
		if pc, err = net.ListenPacket("udp", args[0]); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(args) == 3 {
		// A connection of its own first, from the socket that then waits: what comes back to it is a reply.
		to, err := net.ResolveUDPAddr("udp4", args[1])
		if err != nil {
			fail("udp ADDR SEND_TO WAIT: " + err.Error())
		}
		wait, err := time.ParseDuration(args[2])
		if err != nil {
			fail("udp ADDR SEND_TO WAIT: " + err.Error())
		}
		if _, err := pc.WriteTo([]byte("hello"), to); err != nil {
			fail("send: " + err.Error())
		}
		fmt.Println("sent")
		_ = pc.SetReadDeadline(time.Now().Add(wait))
	}
	buf := make([]byte, 2048)
	for {
		n, from, err := pc.ReadFrom(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return
		}
		if err != nil {
			fail(err.Error())
		}
		fmt.Printf("got %q from %s\n", buf[:n], from)
	}
}

// spoof sends one UDP datagram with a forged IPv4 source. With IPPROTO_RAW the packet carries its own IP header;
// the kernel fills in its length and checksum, and a UDP checksum of zero means none.
func spoof(args []string) {
	if len(args) != 3 {
		fail("spoof SRC DST:PORT PAYLOAD")
	}
	src := net.ParseIP(args[0]).To4()
	dst, err := net.ResolveUDPAddr("udp4", args[1])
	if src == nil || err != nil || dst.IP.To4() == nil {
		fail("spoof SRC DST:PORT PAYLOAD: IPv4 only")
	}
	payload := []byte(args[2])
	datagram := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(datagram[0:], 40000)
	binary.BigEndian.PutUint16(datagram[2:], uint16(dst.Port))      //nolint:gosec // G115: a port
	binary.BigEndian.PutUint16(datagram[4:], uint16(len(datagram))) //nolint:gosec // G115: a short payload
	copy(datagram[8:], payload)
	header := make([]byte, 20)
	header[0] = 0x45                                                          // IPv4, five words of header
	binary.BigEndian.PutUint16(header[2:], uint16(len(header)+len(datagram))) //nolint:gosec // G115: as above
	header[8] = 64                                                            // TTL
	header[9] = syscall.IPPROTO_UDP
	copy(header[12:16], src)
	copy(header[16:20], dst.IP.To4())
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_RAW, syscall.IPPROTO_RAW)
	if err != nil {
		fail("raw socket: " + err.Error())
	}
	defer func() { _ = syscall.Close(fd) }()
	to := &syscall.SockaddrInet4{}
	copy(to.Addr[:], dst.IP.To4())
	if err := syscall.Sendto(fd, append(header, datagram...), 0, to); err != nil {
		fail("send: " + err.Error())
	}
	fmt.Println("sent")
}

// sniff counts what its network namespace sends to DST over UDP, IPv4 or IPv6: a packet socket of every interface and
// protocol (ETH_P_ALL: only those get the packets a host sends, as tcpdump does; SOCK_DGRAM: without the link
// header), with only the packets of DST's family the kernel marks as outgoing.
func sniff(args []string) {
	if len(args) != 2 {
		fail("sniff DST DURATION")
	}
	dst := net.ParseIP(args[0])
	d, err := time.ParseDuration(args[1])
	if dst == nil || err != nil {
		fail("sniff DST DURATION: an IP address and a duration")
	}
	htons := func(v uint16) uint16 { return v<<8 | v>>8 }
	v4 := dst.To4() != nil
	proto := uint16(syscall.ETH_P_IPV6)
	if v4 {
		dst, proto = dst.To4(), syscall.ETH_P_IP
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM, int(htons(syscall.ETH_P_ALL)))
	if err != nil {
		fail("packet socket: " + err.Error())
	}
	defer func() { _ = syscall.Close(fd) }()
	tv := syscall.NsecToTimeval((200 * time.Millisecond).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		fail("receive timeout: " + err.Error())
	}
	fmt.Println("listening")
	n := 0
	buf := make([]byte, 1<<16)
	for end := time.Now().Add(d); time.Now().Before(end); {
		m, from, err := syscall.Recvfrom(fd, buf, 0)
		ll, ok := from.(*syscall.SockaddrLinklayer)
		if err != nil || !ok || ll.Pkttype != syscall.PACKET_OUTGOING || ll.Protocol != htons(proto) {
			continue
		}
		p := buf[:m]
		var src, to net.IP
		var udp []byte
		switch {
		case v4 && m >= 28 && p[0]>>4 == 4 && p[9] == syscall.IPPROTO_UDP && m >= int(p[0]&0x0f)*4+4:
			src, to, udp = net.IP(p[12:16]), net.IP(p[16:20]), p[int(p[0]&0x0f)*4:]
		case !v4 && m >= 48 && p[0]>>4 == 6 && p[6] == syscall.IPPROTO_UDP: // a UDP header right after the fixed one
			src, to, udp = net.IP(p[8:24]), net.IP(p[24:40]), p[40:]
		default:
			continue
		}
		if !to.Equal(dst) {
			continue
		}
		n++
		fmt.Printf("to %s from %s on interface %d\n",
			net.JoinHostPort(to.String(), strconv.Itoa(int(binary.BigEndian.Uint16(udp[2:])))),
			net.JoinHostPort(src.String(), strconv.Itoa(int(binary.BigEndian.Uint16(udp)))), ll.Ifindex)
	}
	fmt.Printf("sent %d\n", n)
}

// hold keeps one connection to URL's server and uses it every 200 ms for DURATION: a connection opened before a
// firewall came up. After the first dial it never dials again, so a "fail" means the open connection stopped working.
func hold(args []string) {
	if len(args) != 2 {
		fail("hold URL DURATION")
	}
	d, err := time.ParseDuration(args[1])
	if err != nil {
		fail("hold URL DURATION")
	}
	dials := 0
	tr := &http.Transport{MaxConnsPerHost: 1, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials++
		if dials > 1 {
			return nil, errors.New("no second dial")
		}
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, addr)
	}}
	c := &http.Client{Transport: tr, Timeout: time.Second}
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		resp, err := c.Get(args[0]) //nolint:noctx // the client's timeout bounds it
		if err != nil {
			fmt.Println("fail:", err)
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		fmt.Println("ok")
	}
}

func resolve(args []string) {
	if len(args) != 1 {
		fail("resolve NAME")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupHost(ctx, args[0])
	if err != nil || len(addrs) == 0 {
		fmt.Println("unresolved:", err)
		os.Exit(1)
	}
	fmt.Println("resolved", strings.Join(addrs, " "))
}

func selfcheck() {
	out := map[string]string{}
	f, err := os.Open("/proc/self/status")
	if err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			switch k {
			case "Uid", "Gid", "CapEff", "CapPrm", "CapBnd", "CapAmb", "NoNewPrivs", "Seccomp":
				if ok {
					out[k] = strings.Join(strings.Fields(v), " ")
				}
			}
		}
		_ = f.Close()
	}
	out["root_writable"] = strconv.FormatBool(os.WriteFile("/probe-root-test", []byte("x"), 0o600) == nil)
	out["tmp_writable"] = strconv.FormatBool(os.WriteFile("/tmp/probe-tmp-test", []byte("x"), 0o600) == nil)
	self, _ := os.ReadFile("/proc/self/exe")
	execOK := false
	if os.WriteFile("/tmp/probe-copy", self, 0o700) == nil { //nolint:gosec // G306: a copy to try exec on /tmp
		execOK = exec.Command("/tmp/probe-copy", "resolve", "localhost").Run() == nil
	}
	out["tmp_exec"] = strconv.FormatBool(execOK)
	_ = json.NewEncoder(os.Stdout).Encode(out)
}
