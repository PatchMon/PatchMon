package vulninv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"reflect"
	"testing"
	"time"
)

func TestParseOSRelease(t *testing.T) {
	o := ParseOSRelease("NAME=\"Linux Mint\"\nID=linuxmint\nID_LIKE=\"ubuntu debian\"\nVERSION_ID=\"22\"\nVERSION_CODENAME=wilma\nUBUNTU_CODENAME=noble\n")
	if o.ID != "linuxmint" || o.Family != "debian" || o.Codename != "noble" {
		t.Fatalf("got %+v", o)
	}
	r := ParseOSRelease("ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"9.4\"\n")
	if r.Family != "rhel" || r.VersionID != "9.4" {
		t.Fatalf("got %+v", r)
	}
}

func TestPURLs(t *testing.T) {
	p := Package{Name: "libssl3t64", Version: "3.0.13-0ubuntu3.4", Arch: "arm64", Source: "openssl", SourceVersion: "3.0.13-0ubuntu3.4"}
	if got := DebPURL("ubuntu", p, "noble"); got != "pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?arch=arm64&distro=noble" {
		t.Fatalf("ubuntu purl %s", got)
	}
	if got := DebPURL("debian", p, "bookworm"); got != "pkg:deb/debian/openssl@3.0.13-0ubuntu3.4?arch=arm64&distro=bookworm" {
		t.Fatalf("debian purl %s", got)
	}
	if got := DebPURL("ubuntu", Package{Name: "bind9-host", Version: "1:9.18.39-0ubuntu0.24.04.7", Arch: "arm64"}, "noble"); got != "pkg:deb/ubuntu/bind9-host@1:9.18.39-0ubuntu0.24.04.7?arch=arm64&distro=noble" {
		t.Fatalf("epoch purl %s", got)
	}
	o := OSInfo{ID: "rocky", VersionID: "9.4"}
	if got := RPMPURL(o, "openssl", "1", "3.0.7-27.el9", "x86_64"); got != "pkg:rpm/rocky/openssl@3.0.7-27.el9?arch=x86_64&distro=rocky-9.4&epoch=1" {
		t.Fatalf("rpm purl %s", got)
	}
	if got := GoPURL("golang.org/x/text", "v0.3.7"); got != "pkg:golang/golang.org/x/text@v0.3.7" {
		t.Fatalf("go purl %s", got)
	}
	if got := GoStdlibVersion("go1.22.1 X:boringcrypto"); got != "1.22.1" {
		t.Fatalf("stdlib %s", got)
	}
	if got := GoStdlibVersion("devel"); got != "" {
		t.Fatalf("devel stdlib %s", got)
	}
}

func TestParseDpkgQuery(t *testing.T) {
	out := "openssl\t3.0.13-0ubuntu3.4\tarm64\t\t\tii \nlibssl3t64\t3.0.13-0ubuntu3.4\tarm64\topenssl\t3.0.13-0ubuntu3.4\tii \ngone\t1.0\tall\t\t\trc \n"
	got := ParseDpkgQuery(out)
	if len(got) != 2 || got[0].Source != "openssl" || got[1].Source != "openssl" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseAptUpgradableAndChangelog(t *testing.T) {
	ups := ParseAptUpgradable("Listing...\ncurl/noble-updates,noble-security 8.5.0-2ubuntu10.16 arm64 [upgradable from: 8.5.0-2ubuntu10.15]\n")
	if len(ups) != 1 || ups[0].Name != "curl" || ups[0].Candidate != "8.5.0-2ubuntu10.16" || ups[0].Installed != "8.5.0-2ubuntu10.15" {
		t.Fatalf("got %+v", ups)
	}
	cl := `curl (8.5.0-2ubuntu10.16) noble-security; urgency=medium

  * SECURITY UPDATE: thing
    - CVE-2025-0001
    - CVE-2025-0002 and CVE-2025-0001 again

 -- Someone <x@y>  Mon, 01 Sep 2026 10:00:00 +0000

curl (8.5.0-2ubuntu10.15) noble-security; urgency=medium

  * CVE-2024-9999

 -- Someone <x@y>  Mon, 01 Aug 2026 10:00:00 +0000
`
	if got := ChangelogCVEs(cl, "8.5.0-2ubuntu10.15"); !reflect.DeepEqual(got, []string{"CVE-2025-0001", "CVE-2025-0002"}) {
		t.Fatalf("got %v", got)
	}
	if got := ChangelogCVEs(cl, "not-there"); !reflect.DeepEqual(got, []string{"CVE-2025-0001", "CVE-2025-0002"}) {
		t.Fatalf("unknown installed got %v", got)
	}
}

func TestParseDnfUpdateinfo(t *testing.T) {
	out := "CVE-2024-0001 Important/Sec. openssl-1:3.0.7-27.el9.x86_64\nCVE-2024-0002 Moderate/Sec.  openssl-1:3.0.7-27.el9.x86_64\nCVE-2024-0003 Low/Sec. kernel-5.14.0-427.el9.x86_64\n"
	got := ParseDnfUpdateinfoCVEs(out)
	if len(got) != 2 || got[0].Package != "openssl" || got[0].CandidateVersion != "1:3.0.7-27.el9" || len(got[0].CVEs) != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestShadowPasswordState(t *testing.T) {
	cases := map[string]string{"": "empty", "!": "locked", "!$6$abc": "locked", "*": "none", "!!": "locked", "$y$j9T$abc": "set"}
	for in, want := range cases {
		if got := ShadowPasswordState(in); got != want {
			t.Errorf("%q: got %s want %s", in, got, want)
		}
	}
}

func TestParseSS(t *testing.T) {
	out := `udp   UNCONN 0      0         127.0.0.53%lo:53         0.0.0.0:*    users:(("systemd-resolve",pid=600,fd=14))
tcp   LISTEN 0      4096            0.0.0.0:22         0.0.0.0:*    users:(("sshd",pid=900,fd=3),("systemd",pid=1,fd=50))
tcp   LISTEN 0      511                [::]:443           [::]:*    users:(("nginx",pid=1200,fd=7))
tcp   LISTEN 0      4096                  *:8088             *:*    users:(("demo-svc",pid=1300,fd=3))
tcp   ESTAB  0      0          10.0.0.5:22      10.0.0.9:5000
`
	got := ParseSS(out)
	if len(got) != 4 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].Public || got[0].Address != "127.0.0.53" || got[0].Process != "systemd-resolve" {
		t.Fatalf("resolver %+v", got[0])
	}
	if !got[1].Public || got[1].Port != 22 || got[1].PID != 900 || got[1].Process != "sshd" {
		t.Fatalf("sshd %+v", got[1])
	}
	if got[2].Address != "::" || got[2].Port != 443 {
		t.Fatalf("nginx %+v", got[2])
	}
	if got[3].Address != "0.0.0.0" || got[3].Port != 8088 {
		t.Fatalf("demo %+v", got[3])
	}
}

func TestParseProcNet(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 12345 1 0000000000000000 100 0 0 10 0
   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 222 1 0000000000000000 100 0 0 10 0
   2: 0500000A:0016 0900000A:1388 01 00000000:00000000 00:00000000 00000000     0        0 333 1 0000000000000000 100 0 0 10 0
`
	got := ParseProcNet(tcp, "tcp", map[string]int{"12345": 900})
	if len(got) != 2 || got[0].Port != 22 || !got[0].Public || got[0].PID != 900 || got[1].Address != "127.0.0.1" || got[1].Public {
		t.Fatalf("got %+v", got)
	}
}

func TestParseUFWStatus(t *testing.T) {
	out := `Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)
New profiles: skip

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW IN    Anywhere
443/tcp                    ALLOW IN    10.0.0.0/8
22/tcp (v6)                ALLOW IN    Anywhere (v6)
`
	fw := ParseUFWStatus(out)
	if !fw.Active || fw.DefaultInbound != "deny" || len(fw.Rules) != 3 {
		t.Fatalf("got %+v", fw)
	}
	if fw.Rules[0].Port != "22" || fw.Rules[0].Action != "allow" || fw.Rules[0].Source != "any" || fw.Rules[1].Source != "10.0.0.0/8" {
		t.Fatalf("rules %+v", fw.Rules)
	}
	if ParseUFWStatus("Status: inactive\n").Active {
		t.Fatal("inactive parsed as active")
	}
}

func TestParseIptablesAndNft(t *testing.T) {
	fw := ParseIptables("-P INPUT DROP\n-A INPUT -p tcp -m tcp --dport 22 -j ACCEPT\n-A INPUT -s 10.0.0.0/8 -p tcp --dport 5432 -j ACCEPT\n")
	if !fw.Active || fw.DefaultInbound != "deny" || len(fw.Rules) != 2 || fw.Rules[1].Source != "10.0.0.0/8" || fw.Rules[0].Port != "22" {
		t.Fatalf("iptables %+v", fw)
	}
	if ParseIptables("-P INPUT ACCEPT\n").Active {
		t.Fatal("accept-all iptables parsed as active")
	}
	nft := `table inet filter {
	chain input {
		type filter hook input priority filter; policy drop;
		ct state established,related accept
		tcp dport 22 accept
		tcp dport { 80, 443 } accept
	}
	chain output {
		type filter hook output priority filter; policy accept;
	}
}`
	n := ParseNftRuleset(nft)
	if !n.Active || n.DefaultInbound != "deny" || len(n.Rules) != 3 || n.Rules[1].Port != "22" || n.Rules[2].Port != "80, 443" {
		t.Fatalf("nft %+v", n)
	}
}

func TestParseFirewalld(t *testing.T) {
	fw := ParseFirewalldListAll("public (active)\n  target: default\n  services: ssh dhcpv6-client\n  ports: 8080/tcp\n")
	if fw.DefaultInbound != "deny" || len(fw.Rules) != 3 || fw.Rules[2].Port != "8080" {
		t.Fatalf("got %+v", fw)
	}
}

func TestParseLastlogAndLast(t *testing.T) {
	ll := `Username         Port     From                                       Latest
root                                                                **Never logged in**
iby              pts/1    192.168.5.2                               Tue Nov 11 03:12:44 +0000 2026
`
	got := ParseLastlog(ll)
	if len(got) != 1 || got["iby"] != "2026-11-11T03:12:44Z" {
		t.Fatalf("lastlog %v", got)
	}
	last := `iby      pts/1        192.168.5.2      Tue Nov 11 03:12:44 2026   still logged in
iby      pts/0        192.168.5.2      Mon Nov 10 01:00:00 2026 - Mon Nov 10 02:00:00 2026  (01:00)
reboot   system boot  6.8.0-142-generic Mon Nov 10 00:59:00 2026   still running

wtmp begins Mon Nov 10 00:59:00 2026
`
	l := ParseLast(last, time.UTC)
	if len(l) != 1 || l["iby"] != "2026-11-11T03:12:44Z" {
		t.Fatalf("last %v", l)
	}
}

func TestParseSudoersUsers(t *testing.T) {
	got := ParseSudoersUsers("Defaults env_reset\n# comment\nroot ALL=(ALL:ALL) ALL\n%sudo ALL=(ALL:ALL) ALL\ndeploy ALL=(ALL) NOPASSWD: ALL\nUser_Alias ADMINS = a, b\n")
	if !reflect.DeepEqual(got, []string{"root", "deploy"}) {
		t.Fatalf("got %v", got)
	}
}

func TestCompareKernel(t *testing.T) {
	if CompareKernel("6.8.0-142-generic", "6.8.0-49-generic") <= 0 {
		t.Fatal("142 should be newer than 49")
	}
	if CompareKernel("5.14.0-427.el9.x86_64", "5.14.0-427.el9.x86_64") != 0 {
		t.Fatal("equal kernels")
	}
}

func TestParseNginxDump(t *testing.T) {
	dump := `nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
# configuration file /etc/nginx/nginx.conf:
http {
    server_tokens off; # comment {
    include /etc/nginx/sites-enabled/*;
}
stream {
    server { listen 5000; }
}
# configuration file /etc/nginx/sites-enabled/default:
server {
	listen 80 default_server;
	server_name _;
	root /var/www/html;
	location / { try_files $uri $uri/ =404; }
}
# configuration file /etc/nginx/sites-enabled/cve-test:
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    server_name cve-test.local www.cve-test.local;
    root /var/www/cve-test;
    ssl_certificate /etc/nginx/ssl/cve-test.crt;
    ssl_certificate_key /etc/nginx/ssl/cve-test.key;
}
`
	sites := ParseNginxDump(dump)
	if len(sites) != 2 {
		t.Fatalf("got %d sites: %+v", len(sites), sites)
	}
	s := sites[1]
	if s.ConfigFile != "/etc/nginx/sites-enabled/cve-test" || len(s.Listen) != 2 || s.Root != "/var/www/cve-test" ||
		!reflect.DeepEqual(s.ServerNames, []string{"cve-test.local", "www.cve-test.local"}) || s.TLS == nil || s.TLS.CertPath != "/etc/nginx/ssl/cve-test.crt" {
		t.Fatalf("site %+v", s)
	}
	if len(sites[0].ServerNames) != 0 || sites[0].Root != "/var/www/html" {
		t.Fatalf("default %+v", sites[0])
	}
	if ParseNginxVersion("nginx version: nginx/1.24.0 (Ubuntu)") != "1.24.0" {
		t.Fatal("nginx version")
	}
}

func TestParseApacheVhosts(t *testing.T) {
	conf := `<VirtualHost *:443>
    ServerName example.com
    ServerAlias www.example.com
    DocumentRoot "/var/www/example"
    SSLEngine on
    SSLCertificateFile /etc/ssl/certs/example.pem
    SSLCertificateKeyFile /etc/ssl/private/example.key
</VirtualHost>`
	sites := ParseApacheVhosts(conf, "/etc/apache2/sites-enabled/example.conf")
	if len(sites) != 1 || len(sites[0].ServerNames) != 2 || sites[0].Root != "/var/www/example" || sites[0].TLS.CertPath != "/etc/ssl/certs/example.pem" || sites[0].Listen[0] != "*:443" {
		t.Fatalf("got %+v", sites)
	}
	if ParseApacheVersion("Server version: Apache/2.4.58 (Ubuntu)\n") != "2.4.58" {
		t.Fatal("apache version")
	}
}

func TestCertInfoSkipsKeys(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	notAfter := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"}, Issuer: pkix.Name{CommonName: "t"}, NotBefore: time.Now(), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not parsed")}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	na, issuer, err := CertInfo(data)
	if err != nil || !na.Equal(notAfter) || issuer != "CN=t" {
		t.Fatalf("got %v %q %v", na, issuer, err)
	}
}

func TestCollectNeverPanicsAndFillsSlices(t *testing.T) {
	inv := newInventory("1.0.0")
	runOne(t.Context(), inv, collector{name: "boom", timeout: time.Second, fn: func(_ context.Context, _ *Inventory) error { panic("x") }})
	if len(inv.CollectorErrors) != 1 || inv.CollectorErrors[0].Collector != "boom" {
		t.Fatalf("got %+v", inv.CollectorErrors)
	}
	if inv.Packages == nil || inv.Firewall.Rules == nil || inv.Kernel.Installed == nil {
		t.Fatal("slices must be non-nil so JSON has [] not null")
	}
}
