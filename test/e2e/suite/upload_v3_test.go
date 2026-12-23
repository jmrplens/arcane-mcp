// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/internal/surfacecall"
)

// Scenarios of the upload domain on Arcane v3.4.1 (backend/internal/upload):
// the session actions themselves, not their consumers (image.upload,
// volume_backup.upload, build.workspace_upload and project.import have
// their own scenarios). TestUploadV3_Sessions runs on manager a's local
// environment with build-workspace and image sessions, which carry no disk
// budget, so they work whatever the host disk. TestUploadV3_Download and
// TestUploadV3_Copy run the project-archive sessions, the only ones whose
// file can be read back (#5341), on agents of their own whose temporary
// directory is a tmpfs, since Arcane stages them only while 5% of the disk
// stays free: the reads of one environment, and a project bundle copied
// chunk by chunk from one agent to another.
// Resources are named mcpe2e-upload-<run>-<surface>-<label>.

// upChunk is the smallest chunk size Arcane accepts, used for every
// two-chunk session (1048576, types.UploadMinChunkSize).
const upChunk = 1 << 20

// upIDRe is the form of an upload ID (upload/service.go uploadIDPattern).
var upIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// upName names a resource or file of this file's scenarios.
func upName(t *T, label string) string {
	return fmt.Sprintf("mcpe2e-upload-%s-%s-%s", runID, t.Surface[:3], label)
}

// upArgs returns args routed to envID (the scenario's default environment
// when empty).
func upArgs(envID string, args map[string]any) map[string]any {
	if envID != "" {
		args["environmentId"] = envID
	}
	return args
}

// upText is n bytes of printable text, a line repeated.
func upText(n int, line string) []byte {
	return bytes.Repeat([]byte(line), n/len(line)+1)[:n]
}

// upBinary is n random bytes with a NUL first, so that the download is
// never taken for text.
func upBinary(t *T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	b[0] = 0
	return b
}

// upNoChunks reports a receivedChunks value with no chunk in it.
func upNoChunks(data map[string]any) bool {
	v := Str(data, "receivedChunks")
	return v == "" || v == "[]" || v == "null"
}

// upCreate opens a session on envID, checks the answer's id and kind and
// registers its deletion (a 404 at cleanup, once consumed, is harmless).
func upCreate(t *T, envID, kind string, body map[string]any) map[string]any {
	t.Helper()
	args := map[string]any{"kind": kind}
	maps.Copy(args, body)
	sess := t.Must("upload.session_create", upArgs(envID, args))
	id := Str(sess, "id")
	if !upIDRe.MatchString(id) || Str(sess, "kind") != kind || sess["complete"] != false || !upNoChunks(sess) {
		t.Fatalf("upload.session_create(%s) = %v", kind, sess)
	}
	platformCleanup(t, "upload.session_delete", upArgs(envID, map[string]any{"kind": kind, "uploadId": id}))
	return sess
}

// upPut sends one chunk as raw bytes and returns the session.
func upPut(t *T, envID, kind, id string, index int, data []byte) map[string]any {
	t.Helper()
	return t.Must("upload.chunk_put", upArgs(envID, map[string]any{
		"kind": kind, "uploadId": id, "index": index, "contentBase64": base64.StdEncoding.EncodeToString(data),
	}))
}

// upWantFail runs a call that must fail and checks that its text holds
// every one of want.
func upWantFail(t *T, id string, args map[string]any, confirm bool, want ...string) string {
	t.Helper()
	msg := t.MustFail(id, args, confirm)
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Fatalf("%s(%v): error %q does not contain %q", id, args, msg, w)
		}
	}
	return msg
}

// upBlob returns the embedded download of a result, nil when it has none.
func upBlob(res *surfacecall.Result) []byte {
	for _, c := range res.Raw.Content {
		if b := coreEmbeddedBlob(c); b != nil {
			return b
		}
	}
	return nil
}

// TestUploadV3_Sessions runs session_create, chunk_put, session_get and
// session_delete on manager a's local environment: the answer's shape and
// the refusals of a create, chunks out of order and re-sent, the kind
// checks, and a delete refused without confirm with its note and then gone
// for good. chunk_get and session_download refuse the kinds used here with
// Arcane's own 403.
func TestUploadV3_Sessions(t *testing.T) {
	EachSurface(t, func(t *T) {
		id, name, size := upTextSession(t)
		upGetAndDelete(t, id, name, size)
		upImageSession(t)
	})
}

// upWorkspace is the kind of the text sessions: no disk budget, any name.
const upWorkspace = "build-workspace"

// upTextSession creates a two-chunk build-workspace session (with the
// create refusals), sends its chunks out of order (with the chunk_put
// refusals) and the last one twice. It returns the session's id, filename
// and size.
func upTextSession(t *T) (id, name string, size int) {
	t.Helper()
	const kind = upWorkspace
	name = upName(t, "ws.txt")
	head := upText(upChunk, "mcpe2e upload chunk zero line\n")
	tail := []byte("mcpe2e upload tail, first version\n")
	size = upChunk + len(tail)

	// The answer: directory part dropped, totalChunks from chunkSize,
	// nothing received yet.
	sess := upCreate(t, "", kind, map[string]any{"filename": "dir/sub\\" + name, "size": size, "chunkSize": upChunk})
	id = Str(sess, "id")
	if Str(sess, "filename") != name || Str(sess, "size") != strconv.Itoa(size) ||
		Str(sess, "chunkSize") != strconv.Itoa(upChunk) || Str(sess, "totalChunks") != "2" {
		t.Fatalf("upload.session_create = %v", sess)
	}

	// Refusals of a create (422): a suffix the kind refuses, a chunk size
	// out of bounds, an image over maxImageUploadSize.
	upWantFail(t, "upload.session_create", map[string]any{"kind": "image", "filename": upName(t, "img.zip"), "size": 10}, false,
		"file type not allowed for image uploads")
	upWantFail(t, "upload.session_create", map[string]any{"kind": kind, "filename": name, "size": 10, "chunkSize": 1000}, false,
		"chunk size must be between 1048576 and 52428800 bytes")
	upWantFail(t, "upload.session_create", map[string]any{"kind": "image", "filename": upName(t, "img.tar"), "size": int64(1) << 40}, false,
		"exceeds maximum allowed size")

	// The last chunk first: received, not complete.
	got := upPut(t, "", kind, id, 1, tail)
	if Str(got, "receivedChunks") != "[1]" || got["complete"] != false {
		t.Fatalf("upload.chunk_put(1) = %v", got)
	}
	upWantFail(t, "upload.chunk_put", map[string]any{"kind": kind, "uploadId": id, "index": 0, "content": "short"}, false,
		"chunk 0 is 5 bytes, expected 1048576")
	upWantFail(t, "upload.chunk_put", map[string]any{"kind": kind, "uploadId": id, "index": 2, "content": "x"}, false,
		"chunk index 2 out of range [0,2)")
	upWantFail(t, "upload.chunk_put", map[string]any{"kind": "image", "uploadId": id, "index": 0, "content": "x"}, false,
		"session is for build-workspace uploads")
	got = upPut(t, "", kind, id, 0, head)
	if Str(got, "receivedChunks") != "[0,1]" || got["complete"] != true {
		t.Fatalf("upload.chunk_put(0) = %v", got)
	}

	// Re-sending a chunk is accepted and changes no count (that it
	// overwrites the bytes is read back in upReadChunks).
	if got = upPut(t, "", kind, id, 1, tail); Str(got, "receivedChunks") != "[0,1]" || got["complete"] != true {
		t.Fatalf("upload.chunk_put(1) again = %v", got)
	}
	return id, name, size
}

// upGetAndDelete checks the complete session of upTextSession with
// session_get (the reads changed nothing, the kind check, an unknown ID),
// session_download's refusal of its kind, and session_delete: refused
// without confirm with its note, then gone for good.
func upGetAndDelete(t *T, id, name string, size int) {
	t.Helper()
	const kind = upWorkspace
	got := t.Must("upload.session_get", map[string]any{"kind": kind, "uploadId": id})
	if got["complete"] != true || Str(got, "receivedChunks") != "[0,1]" || Str(got, "filename") != name ||
		Str(got, "size") != strconv.Itoa(size) || Str(got, "chunkSize") != strconv.Itoa(upChunk) || Str(got, "createdAt") == "" {
		t.Fatalf("upload.session_get = %v", got)
	}
	upWantFail(t, "upload.session_get", map[string]any{"kind": "image", "uploadId": id}, false, "session is for build-workspace uploads")
	upWantFail(t, "upload.session_get", map[string]any{"kind": kind, "uploadId": "0000000000000000"}, false, "Upload session not found")

	// Only project-archive sessions can be read back.
	upNotReadable(t, "upload.session_download", map[string]any{"kind": kind, "uploadId": id})
	upNotReadable(t, "upload.chunk_get", map[string]any{"kind": kind, "uploadId": id, "index": 0})

	upWantFail(t, "upload.session_delete", map[string]any{"kind": kind, "uploadId": id}, false,
		"upload.session_delete is destructive", "deleted for good")
	if after := t.Must("upload.session_get", map[string]any{"kind": kind, "uploadId": id}); after["complete"] != true {
		t.Fatalf("the refused delete changed the session: %v", after)
	}
	t.MustConfirm("upload.session_delete", map[string]any{"kind": kind, "uploadId": id})
	upWantFail(t, "upload.session_get", map[string]any{"kind": kind, "uploadId": id}, false, "Upload session not found")
	upWantFail(t, "upload.session_delete", map[string]any{"kind": kind, "uploadId": id}, true, "Upload session not found")
}

// upNotReadable checks that reading a session of a kind other than
// project-archive back answers Arcane's 403: no size refusal of ours, and
// a hint that does not blame the credential.
func upNotReadable(t *T, id string, args map[string]any) {
	t.Helper()
	msg := upWantFail(t, id, args, false, Str(args, "kind")+" uploads cannot be downloaded", "Arcane gives its reason above")
	if statusOf(msg) != 403 || strings.Contains(msg, "ARCANE_MCP_MAX_DOWNLOAD_BYTES") || strings.Contains(msg, "refused this credential's access") {
		t.Fatalf("%s of a %s session: %q", id, Str(args, "kind"), msg)
	}
}

// upImageSession sends a one-chunk image session with chunkSize left out
// and the suffix in capitals, which cannot be read back either.
func upImageSession(t *T) {
	t.Helper()
	bin := upBinary(t, 4096)
	img := upCreate(t, "", "image", map[string]any{"filename": upName(t, "img.TAR"), "size": len(bin)})
	if Str(img, "chunkSize") != "10485760" || Str(img, "totalChunks") != "1" {
		t.Fatalf("upload.session_create(image) = %v", img)
	}
	if got := upPut(t, "", "image", Str(img, "id"), 0, bin); got["complete"] != true {
		t.Fatalf("upload.chunk_put(image) = %v", got)
	}
	upNotReadable(t, "upload.chunk_get", map[string]any{"kind": "image", "uploadId": Str(img, "id"), "index": 0})
}

// upReadChunks reads the chunks of a project-archive session of envID, the
// only kind Arcane reads back (#5341): refused until every chunk is there,
// a text chunk re-sent before the read comes back with its last bytes, a
// binary one as an embedded blob byte for byte, and one over the suite's
// ARCANE_MCP_MAX_DOWNLOAD_BYTES (8 MiB) as a note without bytes. The reads
// change nothing.
func upReadChunks(t *T, envID string) {
	t.Helper()
	const kind = "project-archive"
	on := func(id string, index int) map[string]any {
		return upArgs(envID, map[string]any{"kind": kind, "uploadId": id, "index": index})
	}
	head := upText(upChunk, "mcpe2e upload chunk zero line\n")
	first, last := []byte("mcpe2e upload tail, first version\n"), []byte("mcpe2e upload tail, other version\n")
	size := upChunk + len(last)
	id := Str(upCreate(t, envID, kind, map[string]any{"filename": upName(t, "read.tar.gz"), "size": size, "chunkSize": upChunk}), "id")
	upPut(t, envID, kind, id, 1, first)
	if msg := upWantFail(t, "upload.chunk_get", on(id, 1), false, "Upload session is incomplete", "1 of 2 chunks received"); statusOf(msg) != 409 {
		t.Fatalf("upload.chunk_get of an incomplete session = %s, want 409", msg)
	}
	upPut(t, envID, kind, id, 0, head)
	upPut(t, envID, kind, id, 1, last)
	read := t.Must("upload.chunk_get", on(id, 1))
	if Str(read, "content") != string(last) || Str(read, "bytes") != strconv.Itoa(len(last)) || Str(read, "contentType") != "application/octet-stream" {
		t.Fatalf("upload.chunk_get(1) = %v", read)
	}
	if read = t.Must("upload.chunk_get", on(id, 0)); Str(read, "content") != string(head) {
		t.Fatalf("upload.chunk_get(0): %s bytes, not chunk zero as sent", Str(read, "bytes"))
	}
	if msg := upWantFail(t, "upload.chunk_get", on(id, 2), false, "out of range [0,2)"); statusOf(msg) != 422 {
		t.Fatalf("upload.chunk_get out of range = %s, want 422", msg)
	}
	if got := t.Must("upload.session_get", upArgs(envID, map[string]any{"kind": kind, "uploadId": id})); got["complete"] != true ||
		Str(got, "receivedChunks") != "[0,1]" || Str(got, "size") != strconv.Itoa(size) {
		t.Fatalf("upload.session_get after the reads = %v", got)
	}

	bin := upBinary(t, 4096)
	bid := Str(upCreate(t, envID, kind, map[string]any{"filename": upName(t, "read-bin.tgz"), "size": len(bin)}), "id")
	upPut(t, envID, kind, bid, 0, bin)
	res := t.MustResult("upload.chunk_get", on(bid, 0), false)
	if Str(res.Data, "encoding") != "base64" || Str(res.Data, "bytes") != strconv.Itoa(len(bin)) || Str(res.Data, "content") != "" {
		t.Fatalf("upload.chunk_get(binary) = %v", res.Data)
	}
	if blob := upBlob(res); !bytes.Equal(blob, bin) {
		t.Fatalf("upload.chunk_get(binary): the blob is %d bytes, not the chunk sent", len(blob))
	}

	big := upBinary(t, 9<<20)
	gid := Str(upCreate(t, envID, kind, map[string]any{"filename": upName(t, "read-big.tgz"), "size": len(big), "chunkSize": len(big)}), "id")
	if got := upPut(t, envID, kind, gid, 0, big); got["complete"] != true {
		t.Fatalf("upload.chunk_put(9 MiB) = %v", got)
	}
	res = t.MustResult("upload.chunk_get", on(gid, 0), false)
	if !strings.Contains(Str(res.Data, "note"), "Binary download exceeds") || Str(res.Data, "encoding") != "" {
		t.Fatalf("upload.chunk_get over the cap = %v", res.Data)
	}
	if upBlob(res) != nil {
		t.Fatalf("upload.chunk_get over the cap attached a blob")
	}
	t.MustConfirm("upload.session_delete", upArgs(envID, map[string]any{"kind": kind, "uploadId": gid}))

	// A volume-backup session sent to an agent is refused there too.
	vol := Str(upCreate(t, envID, "volume-backup", map[string]any{"filename": upName(t, "read-vol.tgz"), "size": 4}), "id")
	upPut(t, envID, "volume-backup", vol, 0, []byte("data"))
	upNotReadable(t, "upload.chunk_get", upArgs(envID, map[string]any{"kind": "volume-backup", "uploadId": vol, "index": 0}))
}

// TestUploadV3_Copy copies a project from one agent of its own to another
// as the actions' texts say: project.export there, the session's chunks
// read with upload.chunk_get and sent with upload.chunk_put into a session
// of the same kind, size and chunkSize here, and project.import of it. The
// source session stays until session_delete.
func TestUploadV3_Copy(t *testing.T) {
	src := upAgent(t, "src")
	if src == "" {
		return
	}
	dst := upAgent(t, "dst")
	EachSurface(t, func(t *T) {
		const kind = "project-archive"
		name := upName(t, "copy")
		const env = "MARK=copied\n"
		compose := "services:\n  app:\n    image: " + whImage + "\n    command: [\"echo\", \"${MARK}\"]\n"
		project := pv3Create(t, src, name, compose, env)
		exported := t.Must("project.export", upArgs(src, map[string]any{"projectId": project}))
		from := Str(exported, "id")
		if from == "" || Str(exported, "kind") != kind || Str(exported, "complete") != "true" {
			t.Fatalf("project.export = %v", exported)
		}
		platformCleanup(t, "upload.session_delete", upArgs(src, map[string]any{"kind": kind, "uploadId": from}))

		to := Str(upCreate(t, dst, kind, map[string]any{
			"filename": Str(exported, "filename"), "size": exported["size"], "chunkSize": exported["chunkSize"],
		}), "id")
		total := int(coreNum(exported, "totalChunks"))
		for i := range total {
			res := t.MustResult("upload.chunk_get", upArgs(src, map[string]any{"kind": kind, "uploadId": from, "index": i}), false)
			data := upBlob(res)
			if data == nil {
				data = []byte(Str(res.Data, "content"))
			}
			upPut(t, dst, kind, to, i, data)
		}
		if got := t.Must("upload.session_get", upArgs(dst, map[string]any{"kind": kind, "uploadId": to})); total == 0 || got["complete"] != true {
			t.Fatalf("the copied session of %d chunks = %v", total, got)
		}

		imported := t.Must("project.import", upArgs(dst, map[string]any{"uploadId": to, "name": name}))
		copyID := Str(imported, "id")
		if copyID == "" || Str(imported, "name") != name {
			t.Fatalf("project.import of the copy = %v", imported)
		}
		t.Cleanup("project.destroy", upArgs(dst, map[string]any{"projectId": copyID, "removeFiles": true, "removeVolumes": true}))
		if c := t.Must("project.compose", upArgs(dst, map[string]any{"projectId": copyID})); Str(c, "composeContent") != compose || Str(c, "envContent") != env {
			t.Fatalf("project.compose of the copy = %v", c)
		}
		// The import used the copy up, the source is still there.
		upGone(t, dst, to)
		if kept := t.Must("upload.session_get", upArgs(src, map[string]any{"kind": kind, "uploadId": from})); kept["complete"] != true {
			t.Fatalf("the source session after the copy = %v", kept)
		}
		t.MustConfirm("upload.session_delete", upArgs(src, map[string]any{"kind": kind, "uploadId": from}))
		upGone(t, src, from)
	})
}

// TestUploadV3_Download runs the project-archive sessions on an agent of
// its own (see the file comment): the chunk reads, the disk budget's
// refusal, a download refused while a chunk is missing, a text archive and
// a binary one downloaded byte for byte and gone afterwards, and a file
// over ARCANE_MCP_MAX_DOWNLOAD_BYTES refused before the download with the
// session kept.
func TestUploadV3_Download(t *testing.T) {
	envID := upAgent(t, "dl")
	if envID == "" {
		return
	}
	EachSurface(t, func(t *T) {
		const kind = "project-archive"
		on := func(args map[string]any) map[string]any { return upArgs(envID, args) }
		upReadChunks(t, envID)

		// The disk budget: far more than the tmpfs holds.
		upWantFail(t, "upload.session_create", on(map[string]any{"kind": kind, "filename": upName(t, "huge.tar.gz"), "size": int64(1) << 50}), false,
			"more than can be stored while keeping")
		upWantFail(t, "upload.session_create", on(map[string]any{"kind": kind, "filename": upName(t, "p.tar"), "size": 10}), false,
			"file type not allowed for project-archive uploads")

		// A plain-text archive in two chunks (Arcane does not check that a
		// project archive is gzip), so the download compares as text.
		name := upName(t, "text.tar.gz")
		head := upText(upChunk, "mcpe2e upload project archive line\n")
		tail := []byte("mcpe2e upload project archive tail\n")
		sess := upCreate(t, envID, kind, map[string]any{"filename": name, "size": upChunk + len(tail), "chunkSize": upChunk})
		id := Str(sess, "id")
		upPut(t, envID, kind, id, 1, tail)
		upWantFail(t, "upload.session_download", on(map[string]any{"kind": kind, "uploadId": id}), false,
			"Upload session is incomplete", "1 of 2 chunks received")
		if got := upPut(t, envID, kind, id, 0, head); got["complete"] != true {
			t.Fatalf("upload.chunk_put(0) = %v", got)
		}
		got := t.Must("upload.session_get", on(map[string]any{"kind": kind, "uploadId": id}))
		if got["complete"] != true || Str(got, "filename") != name {
			t.Fatalf("upload.session_get = %v", got)
		}
		dl := t.Must("upload.session_download", on(map[string]any{"kind": kind, "uploadId": id}))
		want := string(head) + string(tail)
		if Str(dl, "filename") != name || Str(dl, "bytes") != strconv.Itoa(len(want)) || Str(dl, "content") != want {
			t.Fatalf("upload.session_download: filename %q, %s bytes, content not as sent", Str(dl, "filename"), Str(dl, "bytes"))
		}
		// Arcane drops the session once it has sent the whole file.
		upGone(t, envID, id)
		upWantFail(t, "upload.session_download", on(map[string]any{"kind": kind, "uploadId": id}), false, "Upload session not found")

		// A binary archive comes back as an embedded blob, byte for byte.
		bin := upBinary(t, 64<<10)
		bname := upName(t, "bin.TGZ")
		bs := upCreate(t, envID, kind, map[string]any{"filename": bname, "size": len(bin)})
		upPut(t, envID, kind, Str(bs, "id"), 0, bin)
		res := t.MustResult("upload.session_download", on(map[string]any{"kind": kind, "uploadId": Str(bs, "id")}), false)
		blob := upBlob(res)
		if Str(res.Data, "encoding") != "base64" || Str(res.Data, "filename") != bname || !bytes.Equal(blob, bin) {
			t.Fatalf("upload.session_download(binary) = %v, blob of %d bytes", res.Data, len(blob))
		}
		upGone(t, envID, Str(bs, "id"))

		// Over the cap: refused before the download, the session stays.
		big := upBinary(t, 9<<20)
		gs := upCreate(t, envID, kind, map[string]any{"filename": upName(t, "big.tar.gz"), "size": len(big), "chunkSize": len(big)})
		upPut(t, envID, kind, Str(gs, "id"), 0, big)
		upWantFail(t, "upload.session_download", on(map[string]any{"kind": kind, "uploadId": Str(gs, "id")}), false,
			fmt.Sprintf("the session's file is %d bytes, over ARCANE_MCP_MAX_DOWNLOAD_BYTES", len(big)), "the session stays")
		if kept := t.Must("upload.session_get", on(map[string]any{"kind": kind, "uploadId": Str(gs, "id")})); kept["complete"] != true {
			t.Fatalf("the session refused for its size changed: %v", kept)
		}
		t.MustConfirm("upload.session_delete", on(map[string]any{"kind": kind, "uploadId": Str(gs, "id")}))
		upGone(t, envID, Str(gs, "id"))
	})
}

// upGone waits until a project-archive session of envID answers 404: a
// download drops it once the whole file was read, just after the answer.
func upGone(t *T, envID, id string) {
	t.Helper()
	t.Eventually(15*time.Second, "upload session "+id+" gone", func() bool {
		res := t.Call("upload.session_get", upArgs(envID, map[string]any{"kind": "project-archive", "uploadId": id}), false)
		return res.IsError && strings.Contains(res.Text, "Upload session not found")
	})
}

// upAgent enrolls an agent environment of this test's own on manager a,
// its Arcane agent running in the estate's primary daemon with /app/data
// and /tmp (where uploads are staged, os.TempDir()/arcane-uploads) on
// tmpfs mounts, so that project-archive sessions keep their 5% reserve
// whatever the host disk, and returns its ID, or "" when pulling the agent
// image was excused (pv3Pull). It starts with no project. The container
// (actAgentContainer) has ports and a backup volume of its own, so several
// such agents run at once. Everything goes when t ends, the image too when
// this test pulled it.
func upAgent(t *testing.T, label string) string {
	t.Helper()
	h := newT(t, "dynamic", Options{Env: Local})
	const repo = "ghcr.io/getarcaneapp/agent"
	// up.sh loads the image into the daemon, so pv3Pull pulls nothing
	// (estateHas): ghcr.io rate-limits pulls of an image the daemon holds.
	if !pv3Pull(t, h, "", repo, estate.ArcaneVersion, true) {
		return ""
	}
	name := fmt.Sprintf("mcpe2e-upload-%s-agent-%s", runID, label)
	env := h.Call("environment.create", map[string]any{"name": name}, false)
	envID := Str(env.Data, "id")
	if env.IsError || envID == "" {
		t.Fatalf("environment.create: %s", env.Text)
	}
	h.Cleanup("environment.delete", map[string]any{"environmentId": envID})
	snip := h.Call("environment.deployment_snippets", map[string]any{"environmentId": envID}, false)
	token := Str(snip.Data, "enrollmentToken")
	if snip.IsError || token == "" {
		t.Fatalf("environment.deployment_snippets: %s", snip.Text)
	}
	ctr := h.Call("container.create", actAgentContainer(name, repo+":"+estate.ArcaneVersion, token), false)
	ctrID := Str(ctr.Data, "id")
	if ctr.IsError || ctrID == "" {
		t.Fatalf("container.create (agent): %s", ctr.Text)
	}
	h.Cleanup("container.delete", map[string]any{"containerId": ctrID, "force": true, "volumes": true})
	deadline := time.Now().Add(90 * time.Second)
	for {
		got := h.Call("environment.get", map[string]any{"environmentId": envID}, false)
		if !got.IsError && Str(got.Data, "status") == "online" && Str(got.Data, "connected") == "true" {
			return envID
		}
		if time.Now().After(deadline) {
			logs := h.Call("container.logs", map[string]any{"containerId": ctrID, "tail": "30"}, false)
			t.Fatalf("the upload agent did not come online: %s\nagent logs: %s", got.Text, logs.Text)
		}
		time.Sleep(time.Second)
	}
}
