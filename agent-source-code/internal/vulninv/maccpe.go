package vulninv

import (
	"regexp"
	"strconv"
	"strings"
)

// CPEProduct is one NVD vendor and product an application or formula is matched as, plus any other names NVD files it under.
type CPEProduct struct {
	Vendor    string
	Product   string
	SWEdition string
	Also      []CPEProduct
	norm      func(string) string
}

var cpeVersionRe = regexp.MustCompile(`^[0-9][0-9A-Za-z._-]*$`)

// appCPEs maps bundle identifiers to the NVD product.
var appCPEs = map[string]CPEProduct{
	"com.google.Chrome":                 {Vendor: "google", Product: "chrome"},
	"org.mozilla.firefox":               {Vendor: "mozilla", Product: "firefox", SWEdition: "-"},
	"org.mozilla.thunderbird":           {Vendor: "mozilla", Product: "thunderbird"},
	"com.microsoft.edgemac":             {Vendor: "microsoft", Product: "edge_chromium"},
	"com.brave.Browser":                 {Vendor: "brave", Product: "brave", norm: braveVersion},
	"com.operasoftware.Opera":           {Vendor: "opera", Product: "opera_browser"},
	"org.torproject.torbrowser":         {Vendor: "torproject", Product: "tor_browser"},
	"com.apple.Safari":                  {Vendor: "apple", Product: "safari"},
	"com.apple.dt.Xcode":                {Vendor: "apple", Product: "xcode"},
	"com.apple.Pages":                   {Vendor: "apple", Product: "pages"},
	"com.apple.Numbers":                 {Vendor: "apple", Product: "numbers"},
	"com.apple.Keynote":                 {Vendor: "apple", Product: "keynote"},
	"com.apple.iMovieApp":               {Vendor: "apple", Product: "imovie"},
	"com.microsoft.VSCode":              {Vendor: "microsoft", Product: "visual_studio_code"},
	"com.microsoft.teams2":              {Vendor: "microsoft", Product: "teams"},
	"com.microsoft.teams":               {Vendor: "microsoft", Product: "teams"},
	"com.microsoft.OneDrive":            {Vendor: "microsoft", Product: "onedrive"},
	"us.zoom.xos":                       {Vendor: "zoom", Product: "workplace", Also: []CPEProduct{{Vendor: "zoom", Product: "workplace_desktop"}, {Vendor: "zoom", Product: "meetings"}, {Vendor: "zoom", Product: "zoom"}}},
	"com.docker.docker":                 {Vendor: "docker", Product: "desktop"},
	"com.1password.1password":           {Vendor: "1password", Product: "1password"},
	"com.hnc.Discord":                   {Vendor: "discord", Product: "discord"},
	"org.videolan.vlc":                  {Vendor: "videolan", Product: "vlc_media_player"},
	"org.wireshark.Wireshark":           {Vendor: "wireshark", Product: "wireshark"},
	"com.jetbrains.intellij":            {Vendor: "jetbrains", Product: "intellij_idea"},
	"com.jetbrains.intellij.ce":         {Vendor: "jetbrains", Product: "intellij_idea"},
	"com.jetbrains.pycharm":             {Vendor: "jetbrains", Product: "pycharm"},
	"com.jetbrains.pycharm.ce":          {Vendor: "jetbrains", Product: "pycharm"},
	"com.jetbrains.goland":              {Vendor: "jetbrains", Product: "goland"},
	"com.jetbrains.WebStorm":            {Vendor: "jetbrains", Product: "webstorm"},
	"com.jetbrains.PhpStorm":            {Vendor: "jetbrains", Product: "phpstorm"},
	"com.adobe.Reader":                  {Vendor: "adobe", Product: "acrobat_reader_dc"},
	"com.adobe.Acrobat.Pro":             {Vendor: "adobe", Product: "acrobat_dc"},
	"com.parallels.desktop.console":     {Vendor: "parallels", Product: "parallels_desktop"},
	"com.vmware.fusion":                 {Vendor: "vmware", Product: "fusion"},
	"org.virtualbox.app.VirtualBox":     {Vendor: "oracle", Product: "vm_virtualbox"},
	"com.googlecode.iterm2":             {Vendor: "iterm2", Product: "iterm2"},
	"org.vim.MacVim":                    {Vendor: "vim", Product: "vim"},
	"com.philandro.anydesk":             {Vendor: "anydesk", Product: "anydesk"},
	"com.teamviewer.TeamViewer":         {Vendor: "teamviewer", Product: "teamviewer"},
	"com.tdesktop.Telegram":             {Vendor: "telegram", Product: "telegram_desktop"},
	"org.whispersystems.signal-desktop": {Vendor: "signal", Product: "signal-desktop"},
	"org.inkscape.Inkscape":             {Vendor: "inkscape", Product: "inkscape"},
	"org.libreoffice.script":            {Vendor: "libreoffice", Product: "libreoffice"},
	"org.openvpn.client.app":            {Vendor: "openvpn", Product: "connect"},
	"org.keepassxc.keepassxc":           {Vendor: "keepassxc", Product: "keepassxc"},
	"com.bitwarden.desktop":             {Vendor: "bitwarden", Product: "bitwarden"},
	"io.tailscale.ipn.macsys":           {Vendor: "tailscale", Product: "tailscale"},
	"io.tailscale.ipn.macos":            {Vendor: "tailscale", Product: "tailscale"},
	"com.postmanlabs.mac":               {Vendor: "postman", Product: "postman"},
	"com.nextcloud.desktopclient":       {Vendor: "nextcloud", Product: "desktop"},
	"com.todesktop.230313mzl4w4u92":     {Vendor: "anysphere", Product: "cursor"},
	"md.obsidian":                       {Vendor: "obsidian", Product: "obsidian"},
	"com.termius-dmg.mac":               {Vendor: "termius", Product: "termius"},
}

// formulaCPEs maps homebrew/core formula names, without any @version suffix, to the NVD product.
var formulaCPEs = map[string]CPEProduct{
	"glib":        {Vendor: "gnome", Product: "glib"},
	"libgcrypt":   {Vendor: "gnupg", Product: "libgcrypt"},
	"libidn2":     {Vendor: "gnu", Product: "libidn2"},
	"libssh":      {Vendor: "libssh", Product: "libssh"},
	"libuv":       {Vendor: "libuv", Product: "libuv"},
	"libvpx":      {Vendor: "webmproject", Product: "libvpx"},
	"libx11":      {Vendor: "x.org", Product: "libx11"},
	"mbedtls":     {Vendor: "arm", Product: "mbed_tls"},
	"neovim":      {Vendor: "neovim", Product: "neovim"},
	"net-snmp":    {Vendor: "net-snmp", Product: "net-snmp"},
	"nettle":      {Vendor: "nettle_project", Product: "nettle"},
	"bash":        {Vendor: "gnu", Product: "bash"},
	"bind":        {Vendor: "isc", Product: "bind"},
	"c-ares":      {Vendor: "c-ares", Product: "c-ares"},
	"caddy":       {Vendor: "caddyserver", Product: "caddy"},
	"composer":    {Vendor: "getcomposer", Product: "composer"},
	"consul":      {Vendor: "hashicorp", Product: "consul"},
	"coreutils":   {Vendor: "gnu", Product: "coreutils"},
	"curl":        {Vendor: "haxx", Product: "curl"},
	"deno":        {Vendor: "deno", Product: "deno"},
	"dnsmasq":     {Vendor: "thekelleys", Product: "dnsmasq"},
	"emacs":       {Vendor: "gnu", Product: "emacs"},
	"expat":       {Vendor: "libexpat_project", Product: "libexpat"},
	"ffmpeg":      {Vendor: "ffmpeg", Product: "ffmpeg"},
	"freetype":    {Vendor: "freetype", Product: "freetype"},
	"gh":          {Vendor: "github", Product: "cli"},
	"ghostscript": {Vendor: "artifex", Product: "ghostscript"},
	"git":         {Vendor: "git-scm", Product: "git"},
	"gnu-tar":     {Vendor: "gnu", Product: "tar"},
	"gnupg":       {Vendor: "gnupg", Product: "gnupg"},
	"gnutls":      {Vendor: "gnu", Product: "gnutls"},
	"go":          {Vendor: "golang", Product: "go"},
	"grafana":     {Vendor: "grafana", Product: "grafana"},
	"gzip":        {Vendor: "gnu", Product: "gzip"},
	"harfbuzz":    {Vendor: "harfbuzz_project", Product: "harfbuzz"},
	"helm":        {Vendor: "helm", Product: "helm"},
	"httpd":       {Vendor: "apache", Product: "http_server"},
	"imagemagick": {Vendor: "imagemagick", Product: "imagemagick"},
	"jpeg-turbo":  {Vendor: "libjpeg-turbo", Product: "libjpeg-turbo"},
	"jq":          {Vendor: "jqlang", Product: "jq"},
	"krb5":        {Vendor: "mit", Product: "kerberos_5"},
	"libarchive":  {Vendor: "libarchive", Product: "libarchive"},
	"libevent":    {Vendor: "libevent_project", Product: "libevent"},
	"libnghttp2":  {Vendor: "nghttp2", Product: "nghttp2"},
	"libpng":      {Vendor: "libpng", Product: "libpng"},
	"libssh2":     {Vendor: "libssh2", Product: "libssh2"},
	"libtasn1":    {Vendor: "gnu", Product: "libtasn1"},
	"libtiff":     {Vendor: "libtiff", Product: "libtiff"},
	"libxml2":     {Vendor: "xmlsoft", Product: "libxml2"},
	"lua":         {Vendor: "lua", Product: "lua"},
	"mariadb":     {Vendor: "mariadb", Product: "mariadb"},
	"mutt":        {Vendor: "mutt", Product: "mutt"},
	"mysql":       {Vendor: "oracle", Product: "mysql_server", Also: []CPEProduct{{Vendor: "oracle", Product: "mysql"}}},
	"nghttp2":     {Vendor: "nghttp2", Product: "nghttp2"},
	"nginx":       {Vendor: "f5", Product: "nginx"},
	"node":        {Vendor: "nodejs", Product: "node.js"},
	"openldap":    {Vendor: "openldap", Product: "openldap"},
	"openssh":     {Vendor: "openbsd", Product: "openssh"},
	"openssl":     {Vendor: "openssl", Product: "openssl"},
	"pcre2":       {Vendor: "pcre", Product: "pcre2"},
	"perl":        {Vendor: "perl", Product: "perl"},
	"php":         {Vendor: "php", Product: "php"},
	"poppler":     {Vendor: "freedesktop", Product: "poppler"},
	"postgresql":  {Vendor: "postgresql", Product: "postgresql"},
	"python":      {Vendor: "python", Product: "python"},
	"qemu":        {Vendor: "qemu", Product: "qemu"},
	"redis":       {Vendor: "redis", Product: "redis"},
	"rsync":       {Vendor: "samba", Product: "rsync"},
	"ruby":        {Vendor: "ruby-lang", Product: "ruby"},
	"rust":        {Vendor: "rust-lang", Product: "rust"},
	"samba":       {Vendor: "samba", Product: "samba"},
	"screen":      {Vendor: "gnu", Product: "screen"},
	"sqlite":      {Vendor: "sqlite", Product: "sqlite"},
	"terraform":   {Vendor: "hashicorp", Product: "terraform"},
	"tor":         {Vendor: "torproject", Product: "tor"},
	"traefik":     {Vendor: "traefik", Product: "traefik"},
	"unbound":     {Vendor: "nlnetlabs", Product: "unbound"},
	"vault":       {Vendor: "hashicorp", Product: "vault"},
	"vim":         {Vendor: "vim", Product: "vim"},
	"webp":        {Vendor: "webmproject", Product: "libwebp"},
	"wget":        {Vendor: "gnu", Product: "wget"},
	"xz":          {Vendor: "tukaani", Product: "xz"},
	"zlib":        {Vendor: "zlib", Product: "zlib"},
}

func plainVersion(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexAny(v, " ("); i >= 0 {
		v = v[:i]
	}
	return v
}

// braveVersion drops the Chromium major that Brave prefixes to its own version (156.1.98.60 is Brave 1.98.60).
func braveVersion(v string) string {
	f := strings.Split(v, ".")
	if n, err := strconv.Atoi(f[0]); err == nil && len(f) == 4 && n >= 70 {
		return strings.Join(f[1:], ".")
	}
	return v
}

// firefoxESR covers both ways NVD files Firefox ESR: the firefox product with sw_edition esr, and the older firefox_esr product.
var firefoxESR = CPEProduct{Vendor: "mozilla", Product: "firefox", SWEdition: "esr", Also: []CPEProduct{{Vendor: "mozilla", Product: "firefox_esr"}}}

func formatCPE(part string, p CPEProduct, version string) string {
	v := plainVersion(version)
	if p.norm != nil {
		v = p.norm(v)
	}
	if !cpeVersionRe.MatchString(v) {
		return ""
	}
	sw := p.SWEdition
	if sw == "" {
		sw = "*"
	}
	return "cpe:2.3:" + part + ":" + p.Vendor + ":" + p.Product + ":" + v + ":*:*:*:" + sw + ":*:*:*"
}

func formatCPEs(p CPEProduct, version string) []string {
	var out []string
	for _, q := range append([]CPEProduct{p}, p.Also...) {
		if q.norm == nil {
			q.norm = p.norm
		}
		if c := formatCPE("a", q, version); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// AppCPEs are the CPEs of a curated application bundle, none for an application NVD cannot be matched on.
func AppCPEs(bundleID, version string, esr bool) []string {
	p, ok := appCPEs[bundleID]
	switch {
	case ok && bundleID == "org.mozilla.firefox" && esr:
		p = firefoxESR
	case !ok && strings.HasPrefix(bundleID, "org.gimp.gimp"):
		p, ok = CPEProduct{Vendor: "gimp", Product: "gimp"}, true
	}
	if !ok {
		return nil
	}
	return formatCPEs(p, version)
}

// FormulaCPEs are the CPEs of a curated homebrew/core formula.
func FormulaCPEs(name, tap, version string) []string {
	if tap != "" && tap != "homebrew/core" {
		return nil
	}
	base, _, _ := strings.Cut(name, "@")
	p, ok := formulaCPEs[base]
	if !ok {
		return nil
	}
	return formatCPEs(p, version)
}

// MacOSCPE is the CPE of the operating system; the agent's Go toolchain needs macOS 12 or later, which NVD names macos, never mac_os_x.
func MacOSCPE(version string) string {
	return formatCPE("o", CPEProduct{Vendor: "apple", Product: "macos"}, version)
}
