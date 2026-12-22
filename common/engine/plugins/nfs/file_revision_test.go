package nfs

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/addp/common/engine/plugin"
	gonfs "github.com/vmware/go-nfs-client/nfs"
)

type revisionTarget struct {
	*evidenceNFSReadTarget
	version uint32
	id      uint64
}

func (r *revisionTarget) LookupAt(parent []byte, name string) (*gonfs.Fattr, []byte, error) {
	a, h, err := r.evidenceNFSReadTarget.LookupAt(parent, name)
	if a != nil && a.Type == gonfs.NF3Reg {
		a.FSID, a.Fileid, a.Ctime.Seconds = 3, r.id, r.version
	}
	return a, h, err
}

func TestFileRevisionBindsNativeObjectAndChangeTime(t *testing.T) {
	conn, target := nfsReadEvidenceFixture(t)
	reader := &revisionTarget{target, 1, 11}
	key := poolKey{server: conn["server"].(string), exportPath: "/owned"}
	poolMu.Lock()
	pool[key].reader = reader
	poolMu.Unlock()
	leaf := plugin.FileItemPath(9, "sources/ 原始.gpkg ")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("abcdef")))
	version := func(expected string) string {
		v, err := VerifiedFileRevision(t.Context(), conn, leaf, expected, false)
		if err != nil || v == "" {
			t.Fatalf("file revision: %v", err)
		}
		return v
	}
	original, data := version(digest), version("")
	if version(digest) != original {
		t.Fatal("same object changed identity")
	}
	reader.version++
	if data != version("") {
		t.Fatal("in-place data update changed file identity")
	}
	reader.id++
	if data == version("") {
		t.Fatal("replacement file retained read access")
	}
	reader.id--
	if version(digest) == original || len(target.readHandles) != 0 {
		t.Fatal("change time ignored or file body read")
	}
	if got, err := VerifiedFileRevision(t.Context(), conn, leaf, digest, true); err != nil || got != version(digest) {
		t.Fatalf("unexpected content revision %q: %v", got, err)
	}
	if _, err := VerifiedFileRevision(t.Context(), conn, leaf, fmt.Sprintf("%x", sha256.Sum256([]byte("changed"))), true); !errors.Is(err, ErrRevisionChanged) {
		t.Fatal("accepted stale scan", err)
	}
	reader.types[leaf.StringPath()] = gonfs.NF3Lnk
	if _, err := VerifiedFileRevision(t.Context(), conn, leaf, "", false); err == nil {
		t.Fatal("accepted replaced symlink")
	}
}
