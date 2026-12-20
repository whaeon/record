package service

import (
	"testing"

	"github.com/whaeon/record/internal/model"
)

func TestSnapshotMatchesRevision(t *testing.T) {
	ir := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	hash := model.IRFingerprint(ir)
	matching := model.SelectionPickList{
		HasSnapshot:        true,
		StrategyRevisionID: 7,
		IRHash:             hash,
	}
	if !snapshotMatchesRevision(matching, 7, hash) {
		t.Fatal("matching snapshot revision/hash should resolve")
	}
	if snapshotMatchesRevision(matching, 6, hash) {
		t.Fatal("different selected revision must not reuse snapshot")
	}
	if snapshotMatchesRevision(matching, 7, model.IRFingerprint(model.StrategyIR{Version: 1, Logic: "and"})) {
		t.Fatal("different IR hash must not reuse snapshot")
	}
	// Zero-hit days are valid snapshots with matching funnel metadata.
	zeroHit := model.SelectionPickList{
		HasSnapshot:        true,
		StrategyRevisionID: 7,
		IRHash:             hash,
		Total:              0,
	}
	if !snapshotMatchesRevision(zeroHit, 7, hash) {
		t.Fatal("zero-hit snapshot with matching metadata should be valid")
	}
	missing := model.SelectionPickList{HasSnapshot: false}
	if snapshotMatchesRevision(missing, 7, hash) {
		t.Fatal("missing snapshot must not resolve")
	}
}

func TestIRFingerprintNormalizesDefaultVersionAndLogic(t *testing.T) {
	a := model.StrategyIR{Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	b := model.StrategyIR{Version: 1, Logic: "and", Conditions: []model.StrategyCondition{
		{Field: model.FieldIsST, Op: "eq", Value: false},
	}}
	if model.IRFingerprint(a) != model.IRFingerprint(b) {
		t.Fatal("default IR version/logic should fingerprint identically")
	}
	c := model.StrategyIR{Version: 1, Logic: "or", Conditions: b.Conditions}
	if model.IRFingerprint(c) == model.IRFingerprint(b) {
		t.Fatal("different logic must produce a different fingerprint")
	}
}
