package embaumement

import "testing"

func TestKVStoreLoadCoWAndDecay(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	snap1, hit1, _, err := store.LoadOrCreate("code_go", "System prompt Go", 12)
	if err != nil {
		t.Fatalf("LoadOrCreate 1: %v", err)
	}
	if hit1 || snap1.PrecisionBits != 16 {
		t.Fatalf("premier chargement devrait créer en FP16 (hit=%v prec=%d)", hit1, snap1.PrecisionBits)
	}

	_, hit2, _, err := store.LoadOrCreate("code_go", "System prompt Go", 12)
	if err != nil || !hit2 {
		t.Fatalf("deuxième chargement devrait être un cache hit (hit=%v err=%v)", hit2, err)
	}

	b, err := store.ForkBranch("code_go", 0)
	if err != nil || b.BranchID == 0 || store.ForkCount() != 1 {
		t.Fatalf("ForkBranch échoué: %+v err=%v", b, err)
	}

	prec, err := store.DecayPrecision("code_go")
	if err != nil || prec != 8 {
		t.Fatalf("DecayPrecision attendu 8, obtenu %d (err=%v)", prec, err)
	}
}
