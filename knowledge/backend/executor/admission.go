package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/addp/common/authorization"
	"github.com/addp/common/execution"
	"gorm.io/gorm"
)

// ErrBindingAckLost indicates a committed binding. Never issue a second grant
// based on a missing response. Consult the owner's durable task instead.
var ErrBindingAckLost = errors.New("execution bound but acknowledgement lost")

// Admit handles one private exchange with the trusted Knowledge request
// handler. Never expose these pipes as a route. The handler supplies fresh
// System AuthContext responses, never a bearer token or a browser actor.
func Admit(ctx context.Context, db *gorm.DB, requests io.Reader, replies io.Writer) error {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		// System must be able to lock the committed pending execution.
		return ErrScope
	}
	reader := bufio.NewReaderSize(requests, (1<<20)+1)
	first, tenant, err := admissionOrigin(ctx, reader)
	if err != nil {
		return err
	}
	line, err := reader.ReadSlice('\n')
	if err != nil || len(line) > (512<<10)+1 {
		return ErrScope
	}
	p, err := Prepare(first, db, tenant, line[:len(line)-1])
	if err != nil {
		return err
	}
	out := json.NewEncoder(replies)
	if err := out.Encode(map[string]string{"execution_id": p.ID, "config_digest": p.Digest}); err != nil {
		return err
	}

	// No transaction spans online issuance. Bind compares the original
	// principal, membership and authorization version after the second check.
	current, tenant, err := admissionOrigin(ctx, reader)
	if err != nil || tenant != p.Actor.Tenant {
		return ErrScope
	}
	var ref struct {
		Directories [][]int64 `json:"directories"`
		ID          int64     `json:"authorization_id"`
		Execution   string    `json:"execution_id"`
		Digest      string    `json:"config_digest"`
		ExpiresAt   time.Time `json:"expires_at"`
	}
	// Up to 100 paths of 4096 bytes, at most one int64 ID per two
	// path bytes. Only this final private frame carries directory IDs.
	line, err = bufio.NewReader(io.LimitReader(reader, 4<<20)).ReadBytes('\n')
	if err != nil || !json.Valid(line) {
		return ErrScope
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&ref) != nil ||
		ref.ID <= 0 || ref.Execution != p.ID || ref.Digest != p.Digest ||
		ref.ExpiresAt.After(time.Now().Add(time.Hour)) {
		return ErrScope
	}
	if err := Bind(current, db, Grant{Pending: p, AuthorizationID: ref.ID, ExpiresAt: ref.ExpiresAt}, ref.Directories); err != nil {
		return err
	}
	if err := out.Encode(map[string]string{"bound": p.ID}); err != nil {
		return ErrBindingAckLost
	}
	return nil
}

func admissionOrigin(ctx context.Context, reader *bufio.Reader) (context.Context, int, error) {
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return nil, 0, ErrScope
	}
	facts, err := authorization.DecodeAuthContext(bytes.NewReader(line))
	if err != nil || facts.Token.Type != "first_party_access_token" || facts.Principal.Type != "user" ||
		facts.Context.TenantID == nil || !facts.Token.ExpiresAt.After(time.Now()) ||
		!slices.Contains(facts.Client.Audiences, "addp.api") ||
		!authorization.HasContextPermissions(facts, "knowledge.library.update", "meta.catalog.read", "manager.data_item.read") {
		return nil, 0, ErrScope
	}
	tenant, err := strconv.Atoi(*facts.Context.TenantID)
	if err != nil {
		return nil, 0, ErrScope
	}
	return execution.WithUserOrigin(ctx, facts), tenant, nil
}
