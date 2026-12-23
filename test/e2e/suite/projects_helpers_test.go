// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// This file holds the shared fixtures of the projects group (project,
// template, git_repository, gitops, customize, variable, updater).

// projGitImage carries git and perl; projGitServerScript turns it into a
// self-contained git smart-HTTP server (git-http-backend is not in the image,
// so a small perl server drives `git upload-pack/receive-pack
// --stateless-rpc` itself), with HTTP basic auth.
const (
	projGitImage    = "alpine/git"
	projGitImageTag = "v2.49.1"
	projGitUser     = "e2e"
	projGitToken    = "e2e-token"
)

// projGitServerScript seeds /srv/git/repo.git with two branches and serves
// /srv/git over HTTP on :8080.
//
// main: stack/compose.yaml (busybox "app" service), stack/.env
// dev:  main plus stack/DEV
const projGitServerScript = `set -e
git config --global user.email e2e@example.com
git config --global user.name e2e
git config --global init.defaultBranch main
git config --global receive.denyCurrentBranch ignore
mkdir -p /srv/git
git init -q --bare /srv/git/repo.git
mkdir -p /w/stack && cd /w && git init -q
printf 'services:\n  app:\n    image: busybox:1.37\n    command: ["sh","-c","echo gitops-${GREETING}; trap \\"exit 0\\" TERM; while true; do sleep 1; done"]\n' > stack/compose.yaml
printf 'GREETING=hello\n' > stack/.env
git add -A && git commit -qm init && git push -q /srv/git/repo.git main
git checkout -qb dev && echo dev > stack/DEV && git add -A && git commit -qm dev && git push -q /srv/git/repo.git dev
cat > /srv/server.pl <<'PERL'
use strict; use warnings;
use IO::Socket::INET; use MIME::Base64; use File::Temp qw(tempfile);
$SIG{CHLD} = 'IGNORE';
my $root = '/srv/git';
my $auth = $ENV{GIT_AUTH} // '';
my $srv = IO::Socket::INET->new(LocalPort => 8080, Listen => 32, ReuseAddr => 1) or die "listen: $!";
print STDOUT "git-http ready\n"; STDOUT->flush;
while (1) {
  my $c = $srv->accept or next;
  my $pid = fork;
  if (!defined $pid) { close $c; next }
  if ($pid) { close $c; next }
  handle($c); close $c; exit 0;
}
sub respond {
  my ($c, $code, $type, $body, $extra) = @_;
  $extra //= '';
  print $c "HTTP/1.1 $code\r\nContent-Type: $type\r\nCache-Control: no-cache\r\nContent-Length: " . length($body) . "\r\n${extra}Connection: close\r\n\r\n" . $body;
}
sub handle {
  my $c = shift;
  binmode $c;
  my $line = <$c> // return;
  $line =~ s/\r?\n$//;
  my ($m, $u) = split / /, $line;
  my %h;
  while (my $l = <$c>) { $l =~ s/\r?\n$//; last if $l eq ''; my ($k, $v) = split /:\s*/, $l, 2; $h{lc $k} = $v; }
  my $body = '';
  if ($h{'content-length'}) { my $n = $h{'content-length'}; while (length($body) < $n) { my $r = read($c, my $buf, $n - length($body)); last unless $r; $body .= $buf; } }
  elsif (lc($h{'transfer-encoding'} // '') eq 'chunked') {
    while (1) { my $sz = <$c> // last; $sz =~ s/\r?\n$//; $sz = hex($sz); if (!$sz) { <$c>; last } my $got = ''; while (length($got) < $sz) { my $r = read($c, my $buf, $sz - length($got)); last unless $r; $got .= $buf; } $body .= $got; <$c>; }
  }
  if (lc($h{'content-encoding'} // '') eq 'gzip') { require IO::Uncompress::Gunzip; my $out; IO::Uncompress::Gunzip::gunzip(\$body => \$out); $body = $out; }
  print STDOUT "$m $u\n"; STDOUT->flush;
  if ($auth ne '') {
    my $a = $h{authorization} // '';
    unless ($a =~ /^Basic\s+(\S+)/ && decode_base64($1) eq $auth) {
      return respond($c, '401 Unauthorized', 'text/plain', "auth required\n", "WWW-Authenticate: Basic realm=\"git\"\r\n");
    }
  }
  my ($path, $q) = split /\?/, $u, 2; $q //= '';
  if ($m eq 'GET' && $path =~ m{^/([\w.-]+\.git)/info/refs$}) {
    my $repo = $1;
    return respond($c, '403 Forbidden', 'text/plain', "smart http only\n") unless $q =~ /service=git-(upload|receive)-pack/;
    my $svc = $1;
    return respond($c, '404 Not Found', 'text/plain', "no repo\n") unless -d "$root/$repo";
    my $out = qx(git $svc-pack --stateless-rpc --advertise-refs $root/$repo);
    my $hdr = "# service=git-$svc-pack\n";
    return respond($c, '200 OK', "application/x-git-$svc-pack-advertisement", sprintf('%04x', length($hdr) + 4) . $hdr . '0000' . $out);
  }
  if ($m eq 'POST' && $path =~ m{^/([\w.-]+\.git)/git-(upload|receive)-pack$}) {
    my ($repo, $svc) = ($1, $2);
    return respond($c, '404 Not Found', 'text/plain', "no repo\n") unless -d "$root/$repo";
    my ($fh, $tmp) = tempfile(); binmode $fh; print $fh $body; close $fh;
    my $out = qx(git $svc-pack --stateless-rpc $root/$repo < $tmp);
    unlink $tmp;
    return respond($c, '200 OK', "application/x-git-$svc-pack-result", $out);
  }
  respond($c, '404 Not Found', 'text/plain', "not found\n");
}
PERL
exec perl /srv/server.pl
`

// projGit is the running git server shared by every scenario of a test.
type projGit struct {
	ContainerID string
	// URL is the repository URL as Arcane (and the agents) reach it.
	URL string
	// Base is the server root (http://docker:port).
	Base string
}

// projGitServer starts a git server on the shared daemon of manager a's
// local environment and removes it when t ends. Start it from the top-level
// test so every surface and environment of that test shares it.
func projGitServer(t *testing.T) *projGit {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	mustPull(h, map[string]any{"imageName": projGitImage, "tag": projGitImageTag})
	name := fmt.Sprintf("mcpe2e-%s-projgit", runID)
	res := h.Call("container.create", map[string]any{
		"name":         name,
		"image":        projGitImage + ":" + projGitImageTag,
		"entrypoint":   []any{"sh", "-c"},
		"cmd":          []any{projGitServerScript},
		"env":          []any{"GIT_AUTH=" + projGitUser + ":" + projGitToken},
		"labels":       map[string]any{"arcane-mcp-e2e": runID},
		"exposedPorts": map[string]any{"8080/tcp": map[string]any{}},
		"hostConfig": map[string]any{
			"portBindings": map[string]any{"8080/tcp": []any{map[string]any{"hostPort": ""}}},
		},
	}, false)
	if res.IsError {
		t.Fatalf("create git server: %s", res.Text)
	}
	id := Str(res.Data, "id")
	t.Cleanup(func() {
		h.Call("container.delete", map[string]any{"containerId": id, "force": true, "volumes": true}, true)
	})
	var port string
	deadline := time.Now().Add(60 * time.Second)
	for {
		got := h.Call("container.get", map[string]any{"containerId": id}, false)
		port = projHostPort(got.Data, "8080")
		if Str(got.Data, "state.status") == "exited" {
			logs := h.Call("container.logs", map[string]any{"containerId": id, "tail": "20"}, false)
			t.Fatalf("git server exited: %s", logs.Text)
		}
		if port != "" {
			logs := h.Call("container.logs", map[string]any{"containerId": id, "tail": "20", "seconds": 1}, false)
			if strings.Contains(logs.Text, "git-http ready") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("git server not ready (port %q)", port)
		}
		time.Sleep(500 * time.Millisecond)
	}
	base := "http://docker:" + port
	return &projGit{ContainerID: id, Base: base, URL: base + "/repo.git"}
}

// projHostPort finds the host port bound to a container port in a
// container.get result, whatever shape the ports field has.
func projHostPort(data map[string]any, containerPort string) string {
	if p := projListedHostPort(data["ports"], containerPort); p != "" {
		return p
	}
	// networkSettings.ports: {"8080/tcp": [{"hostIp":..., "hostPort": "32768"}]}
	ns, _ := data["networkSettings"].(map[string]any)
	ports, _ := ns["ports"].(map[string]any)
	binds, _ := ports[containerPort+"/tcp"].([]any)
	for _, b := range binds {
		if m, isMap := b.(map[string]any); isMap && Str(m, "hostPort") != "" {
			return Str(m, "hostPort")
		}
	}
	return ""
}

// projListedHostPort reads the ports field as a list of port objects
// (privatePort/containerPort with publicPort/hostPort).
func projListedHostPort(ports any, containerPort string) string {
	raw, err := json.Marshal(ports)
	if err != nil {
		return ""
	}
	var list []map[string]any
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	for _, p := range list {
		if fmt.Sprint(p["privatePort"]) != containerPort && fmt.Sprint(p["containerPort"]) != containerPort {
			continue
		}
		for _, k := range []string{"publicPort", "hostPort"} {
			if v, ok := p[k]; ok && fmt.Sprint(v) != "0" && fmt.Sprint(v) != "" {
				return fmt.Sprint(v)
			}
		}
	}
	return ""
}
