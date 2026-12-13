package nfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/addp/common/engine/plugin"
	gonfs "github.com/vmware/go-nfs-client/nfs"
)

func nativePublicationFixture(t *testing.T) (plugin.ConnectionInfo, string) {
	t.Helper()
	if os.Getenv("ADDP_NFS_PUBLICATION_INTEGRATION") != "1" {
		t.Skip("exclusive publication fixture not selected")
	}
	root := os.Getenv("ADDP_NFS_TEST_EXPORT")
	if root == "" {
		t.Fatal("missing owned NFS export")
	}
	if _, e := os.Stat(filepath.Join(root, ".addp-online-owner")); e != nil {
		t.Fatal("export ownership marker missing", e)
	}
	return plugin.ConnectionInfo{"server": "127.0.0.1", "export_path": root, "access_mode": "rw"}, root
}
func TestIntegrationNFSPublicationCompleteFileAndPrivateNamespace(t *testing.T) {
	info, root := nativePublicationFixture(t)
	p := &NFSPlugin{}
	ctx := t.Context()
	request := publicationRequest("native complete immutable content")
	prepared, e := p.PrepareNewFile(ctx, info, request, strings.NewReader("native complete immutable content"))
	if e != nil {
		t.Fatal(e)
	}
	final := filepath.Join(root, "outputs", "difference.gpkg")
	if _, e = os.Stat(final); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("prepare exposed final", e)
	}
	entries, e := p.ListChildren(ctx, info, plugin.FileDirectoryPath(14, "outputs"), plugin.ListOptions{})
	if e != nil {
		t.Fatal(e)
	}
	stage := publicationName(request.OperationID)
	if _, e = os.Stat(filepath.Join(root, "outputs", stage)); e != nil {
		t.Fatal("missing physical sibling", e)
	}
	for _, entry := range entries {
		if entry.Name == stage {
			t.Fatal("temporary file entered catalog")
		}
	}
	if _, e = p.OpenContent(ctx, info, plugin.FileItemPath(14, "outputs/"+stage), plugin.ReadOptions{}); !errors.Is(e, errNFSPrivatePublicationResource) {
		t.Fatal("temporary file read", e)
	}
	// Simulate durable owner storage before dispatch; the private recovery data
	// stays separate from the public request/outputs.
	journal := filepath.Join(t.TempDir(), "owner.receipt")
	if e = os.WriteFile(journal, prepared.ProviderState, 0600); e != nil {
		t.Fatal(e)
	}
	prepared.ProviderState, e = os.ReadFile(journal)
	if e != nil {
		t.Fatal(e)
	}
	out, e := p.PublishNewFile(ctx, info, prepared, plugin.NewFileNotPublished)
	if e != nil || out.Validate(prepared) != nil || out.State != plugin.NewFilePublished {
		t.Fatal(out, e)
	}
	if e = p.CleanupNewFile(ctx, info, prepared, out.State); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(root, "outputs", publicationName(request.OperationID))); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("private stage remains", e)
	}
	reader, e := p.OpenContent(ctx, info, request.Target, plugin.ReadOptions{})
	if e != nil {
		t.Fatal(e)
	}
	source := requireNFSReadSource(t, reader, request.Target)
	source.Paths[0].Segments[len(source.Paths[0].Segments)-1].Name = "not-the-source.gpkg"
	data, e := io.ReadAll(reader)
	reader.Close()
	if e != nil || string(data) != "native complete immutable content" {
		t.Fatal("wrong final bytes", e)
	}
	requireNFSReadSource(t, reader, request.Target)
	// Ordinary exact-leaf deletion remains usable and is separate from cleanup.
	if e = p.DeleteResource(ctx, info, request.Target); e != nil {
		t.Fatal("ordinary delete", e)
	}
	if _, e = os.Stat(final); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("ordinary delete did not remove final", e)
	}
	if e = os.Remove(journal); e != nil {
		t.Fatal(e)
	}
}

func TestIntegrationNFSPublicationInterruptedCopy(t *testing.T) {
	info, root := nativePublicationFixture(t)
	p := &NFSPlugin{}
	req := publicationRequest("complete")
	partial := io.MultiReader(strings.NewReader("part"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := p.PrepareNewFile(t.Context(), info, req, partial); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("interrupted copy did not report the source failure", err)
	}
	for _, name := range []string{"difference.gpkg", publicationName(req.OperationID)} {
		if _, err := os.Lstat(filepath.Join(root, "outputs", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("interrupted copy left a file", name, err)
		}
	}
}

type lostNFSLinkReply struct {
	nfsPublicationProtocol
	calls int
}

func (p *lostNFSLinkReply) LinkHandle(file, parent []byte, name string) error {
	p.calls++
	if e := p.nfsPublicationProtocol.LinkHandle(file, parent, name); e != nil {
		return e
	}
	return io.ErrUnexpectedEOF
}
func nativePublicationProtocol(t *testing.T, info plugin.ConnectionInfo) (nfsPublicationProtocol, func()) {
	t.Helper()
	mount, target, e := dialNFS(plugin.GetString(info, "server"), plugin.GetString(info, "export_path"))
	if e != nil {
		t.Fatal(e)
	}
	reader, e := newNFSRPCReader(target)
	if e != nil {
		mount.Close()
		t.Fatal(e)
	}
	return reader, func() { _ = target.Close(); _ = mount.Unmount(); _ = mount.Close() }
}
func TestIntegrationNFSPublicationLostReplyRecovery(t *testing.T) {
	info, root := nativePublicationFixture(t)
	protocol, closeProtocol := nativePublicationProtocol(t, info)
	defer closeProtocol()
	request := publicationRequest("response loss keeps original bytes")
	prepared, e := prepareNFSFile(t.Context(), protocol, request, strings.NewReader("response loss keeps original bytes"))
	if e != nil {
		t.Fatal(e)
	}
	fault := &lostNFSLinkReply{nfsPublicationProtocol: protocol}
	out, e := publishNFSFile(t.Context(), fault, prepared, plugin.NewFileNotPublished)
	if e == nil || out.State != plugin.NewFileUnknown || fault.calls != 1 {
		t.Fatal(out, e)
	}
	if e = cleanupNFSFile(t.Context(), fault, prepared, plugin.NewFileUnknown); e == nil {
		t.Fatal("unknown stage removed")
	}
	if _, e = os.Stat(filepath.Join(root, "outputs", publicationName(request.OperationID))); e != nil {
		t.Fatal("recovery ownership lost", e)
	}
	// A new protocol transport recovers only the original operation.
	recovered, closeRecovered := nativePublicationProtocol(t, info)
	defer closeRecovered()
	out, e = resolveNFSFile(context.Background(), recovered, prepared)
	if e != nil || out.Validate(prepared) != nil || out.State != plugin.NewFilePublished || fault.calls != 1 {
		t.Fatal(out, e)
	}
	if e = cleanupNFSFile(t.Context(), recovered, prepared, out.State); e != nil {
		t.Fatal(e)
	}
	if data, e := os.ReadFile(filepath.Join(root, "outputs", "difference.gpkg")); e != nil || string(data) != "response loss keeps original bytes" {
		t.Fatal("recovery changed final", e)
	}
	if e = os.Remove(filepath.Join(root, "outputs", "difference.gpkg")); e != nil {
		t.Fatal(e)
	}
}

type racingNativeNFS struct {
	nfsPublicationProtocol
	ready   *sync.WaitGroup
	lookups *atomic.Int32
}

func (p *racingNativeNFS) LookupAt(parent []byte, name string) (*gonfs.Fattr, []byte, error) {
	if name == "difference.gpkg" && p.lookups.Add(1) <= 2 {
		p.ready.Done()
		p.ready.Wait()
		return nil, nil, os.ErrNotExist
	}
	return p.nfsPublicationProtocol.LookupAt(parent, name)
}
func TestIntegrationNFSPublicationConcurrentNoOverwrite(t *testing.T) {
	info, root := nativePublicationFixture(t)
	a, closeA := nativePublicationProtocol(t, info)
	defer closeA()
	b, closeB := nativePublicationProtocol(t, info)
	defer closeB()
	rA, e := prepareNFSFile(t.Context(), a, publicationRequest("first complete content"), strings.NewReader("first complete content"))
	if e != nil {
		t.Fatal(e)
	}
	rB, e := prepareNFSFile(t.Context(), b, publicationRequest("second complete content"), strings.NewReader("second complete content"))
	if e != nil {
		t.Fatal(e)
	}
	var ready sync.WaitGroup
	ready.Add(2)
	var lookups atomic.Int32
	type result struct {
		prepared plugin.PreparedNewFile
		protocol nfsPublicationProtocol
		out      plugin.NewFilePublicationOutcome
		err      error
	}
	results := make(chan result, 2)
	for _, work := range []struct {
		prepared plugin.PreparedNewFile
		protocol nfsPublicationProtocol
	}{{rA, a}, {rB, b}} {
		go func(r plugin.PreparedNewFile, protocol nfsPublicationProtocol) {
			wrapped := &racingNativeNFS{nfsPublicationProtocol: protocol, ready: &ready, lookups: &lookups}
			out, e := publishNFSFile(t.Context(), wrapped, r, plugin.NewFileNotPublished)
			results <- result{r, protocol, out, e}
		}(work.prepared, work.protocol)
	}
	winners, losers := 0, 0
	for range 2 {
		r := <-results
		if r.out.State == plugin.NewFilePublished && r.err == nil {
			winners++
		} else if r.out.State == plugin.NewFileNotPublished && errors.Is(r.err, os.ErrExist) {
			losers++
		} else {
			t.Fatal("not a definite competing result", r.out, r.err)
		}
		if e := cleanupNFSFile(t.Context(), r.protocol, r.prepared, r.out.State); e != nil {
			t.Fatal(e)
		}
	}
	if winners != 1 || losers != 1 {
		t.Fatal(winners, losers)
	}
	data, e := os.ReadFile(filepath.Join(root, "outputs", "difference.gpkg"))
	if e != nil || (string(data) != "first complete content" && string(data) != "second complete content") {
		t.Fatal("partial/overwritten content", string(data), e)
	}
	if e = os.Remove(filepath.Join(root, "outputs", "difference.gpkg")); e != nil {
		t.Fatal(e)
	}
}

type unavailableCreatedIdentity struct {
	nfsPublicationProtocol
	created []byte
}

func (p *unavailableCreatedIdentity) CreateGuarded(parent []byte, name string) ([]byte, error) {
	fh, e := p.nfsPublicationProtocol.CreateGuarded(parent, name)
	p.created = append([]byte(nil), fh...)
	return fh, e
}
func (p *unavailableCreatedIdentity) Attr(fh []byte) (*gonfs.Fattr, error) {
	if len(p.created) > 0 && bytes.Equal(fh, p.created) {
		return nil, io.ErrUnexpectedEOF
	}
	return p.nfsPublicationProtocol.Attr(fh)
}
func TestIntegrationNFSPublicationPreparationUnknownRetainsResidue(t *testing.T) {
	info, root := nativePublicationFixture(t)
	protocol, closeProtocol := nativePublicationProtocol(t, info)
	defer closeProtocol()
	fault := &unavailableCreatedIdentity{nfsPublicationProtocol: protocol}
	request := publicationRequest("not uploaded")
	prepared, e := prepareNFSFile(t.Context(), fault, request, strings.NewReader("not uploaded"))
	var pending *plugin.NewFilePreparationError
	if !errors.As(e, &pending) || !pending.CleanupPending || pending.OperationID != request.OperationID || len(prepared.ProviderState) == 0 {
		t.Fatal("preparation uncertainty omitted", e)
	}
	if _, e = os.Stat(filepath.Join(root, "outputs", publicationName(request.OperationID))); e != nil {
		t.Fatal("actual private creation not retained", e)
	}
	if _, e = os.Stat(filepath.Join(root, "outputs", "difference.gpkg")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("incomplete content exposed", e)
	}
	if e = cleanupNFSFile(t.Context(), fault, prepared, plugin.NewFileNotPublished); e == nil {
		t.Fatal("identity guessed from staged name")
	}
	// Test fixture teardown is the administrator of its whole disposable export;
	// this does NOT turn the business operation into a confirmed cleanup result.
	report := map[string]any{"operation_id": request.OperationID, "preparation": "unknown", "cleanup_pending": true, "original_handle_retained": len(fault.created) > 0, "temporary_file_retained_until_fixture_destroy": true, "final_exposed": false}
	if evidenceDir := os.Getenv("ADDP_NFS_PUBLICATION_ARTIFACT_DIR"); evidenceDir != "" {
		raw, e := json.MarshalIndent(report, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(evidenceDir, "preparation-unknown.json"), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
}

// Ordinary dotfiles outside the reserved pattern are still visible.
func TestIntegrationNFSPublicationSiblingVisibility(t *testing.T) {
	info, root := nativePublicationFixture(t)
	protocol, closeProtocol := nativePublicationProtocol(t, info)
	defer closeProtocol()
	ctx := t.Context()
	_, parent, err := protocol.LookupAt(protocol.Root(), "outputs")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "part"
	const suffix = "-complete"
	req := publicationRequest(prefix + suffix)
	stage := "." + req.OperationID + ".tmp"
	final := req.OperationID + ".gpkg"
	req.Target = plugin.FileItemPath(14, "outputs/"+final)
	dir := filepath.Join(root, "outputs")
	staged := filepath.Join(dir, stage)
	target := filepath.Join(dir, final)
	p := &NFSPlugin{}
	fh, err := protocol.CreateGuarded(parent, stage)
	if err != nil {
		t.Fatal(err)
	}
	if n, e := protocol.WriteHandle(fh, 0, []byte(prefix)); e != nil || n != len(prefix) {
		t.Fatal(n, e)
	}
	if _, e := os.Stat(target); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("premature final", e)
	}
	checkFile := func(name, want string) {
		t.Helper()
		data, e := os.ReadFile(name)
		if e != nil || string(data) != want {
			t.Fatalf("unexpected fixture bytes: %v", e)
		}
	}
	// Same service identity on a separate catalog connection, not an end-user Grant.
	checkObserver := func() {
		t.Helper()
		entries, e := p.ListChildren(ctx, info, plugin.FileDirectoryPath(14, "outputs"), plugin.ListOptions{})
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, entry := range entries {
			if entry.Name == stage {
				found = true
			}
		}
		if !found {
			t.Fatal("ordinary dotfile missing from catalog")
		}
		r, e := p.OpenContent(ctx, info, plugin.FileItemPath(14, "outputs/"+stage), plugin.ReadOptions{})
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		if closeErr := r.Close(); e != nil || closeErr != nil || string(b) != prefix {
			t.Fatal("dotfile read", e, closeErr)
		}
	}
	checkObserver()
	// Observe server-side Unix permissions separately from the NFS client.
	checkPeer := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n", "-u", "nobody", "--", "/usr/bin/test"}, args...)...)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("fixture peer access check: %v %s", e, out)
		}
	}
	checkPeer("-r", staged)
	if a, err := protocol.Attr(fh); err != nil || a.FileMode&0777 != 0644 {
		t.Fatal("unexpected creation mode", err)
	}
	t.Log("partial: final absent, provider listed and read, server peer can read")
	if err = os.Chmod(staged, 0600); err != nil {
		t.Fatal(err)
	}
	checkPeer("-r", dir)
	checkPeer("!", "-r", staged)
	checkObserver()
	t.Log("0600 control: server peer can list but cannot read, provider still listed and read")
	if n, e := protocol.WriteHandle(fh, uint64(len(prefix)), []byte(suffix)); e != nil || n != len(suffix) {
		t.Fatal(n, e)
	}
	if err = protocol.CommitHandle(fh); err != nil {
		t.Fatal(err)
	}
	checkFile(staged, prefix+suffix)
	if err = protocol.LinkHandle(fh, parent, final); err != nil {
		t.Fatal(err)
	}
	checkFile(target, prefix+suffix)
	checkPeer("!", "-r", target)
	a, linked, err := protocol.LookupAt(parent, final)
	if err != nil || !bytes.Equal(fh, linked) || a.FileMode&0777 != 0600 {
		t.Fatal("link changed file or mode", err)
	}
	if err = protocol.RemoveAt(parent, stage); err != nil {
		t.Fatal(err)
	}
	if _, e := os.Stat(staged); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("stage remains", e)
	}
	checkFile(target, prefix+suffix)
	// A second transfer to this name cannot overwrite the first. The loser
	// cleans its own confirmed sibling only, on this single-writer export.
	loser, e := protocol.CreateGuarded(parent, stage)
	if e != nil {
		t.Fatal(e)
	}
	if n, e := protocol.WriteHandle(loser, 0, []byte("other")); e != nil || n != 5 {
		t.Fatal(n, e)
	}
	if e := protocol.CommitHandle(loser); e != nil {
		t.Fatal(e)
	}
	if e := protocol.LinkHandle(loser, parent, final); !errors.Is(e, os.ErrExist) {
		t.Fatal("collision", e)
	}
	if _, current, e := protocol.LookupAt(parent, stage); e != nil || !bytes.Equal(current, loser) {
		t.Fatal("lost cleanup identity", e)
	}
	if e := protocol.RemoveAt(parent, stage); e != nil {
		t.Fatal(e)
	}
	checkFile(target, prefix+suffix)
	if _, e := os.Stat(staged); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("loser remains", e)
	}
	t.Log("EEXIST: winner unchanged, confirmed loser removed")
	if err = os.Remove(target); err != nil {
		t.Fatal(err)
	}
	t.Log("LINK: complete final retained 0600, stage removed independently")
}
