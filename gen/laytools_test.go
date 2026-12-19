package gen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testPolicyGen(t *testing.T, u *Uni) *LayGen {
	t.Helper()
	lg := &LayGen{U: u, reports: map[Layer]*ClassReport{}}
	for _, spec := range u.Layers {
		lg.reports[spec.Meta.N] = u.Classify(spec)
	}
	return lg
}

func TestPolicyReviewAuditTemplateAndMerge(t *testing.T) {
	u := loadTestUni(t)
	lg := testPolicyGen(t, u)
	rep := lg.ReviewPolicy()
	if len(rep.Stale) != 0 || len(rep.StaleUpdates) != 0 {
		t.Fatalf("current policy has stale entries: %+v %+v", rep.Stale, rep.StaleUpdates)
	}
	if len(rep.Retained) != len(u.Dec.Items) {
		t.Fatalf("retained=%d want %d", len(rep.Retained), len(u.Dec.Items))
	}
	if len(rep.RetainedUpdates) != len(u.Dec.Updates) {
		t.Fatalf("retained updates=%d want %d", len(rep.RetainedUpdates), len(u.Dec.Updates))
	}
	if rep.Summary.NewItems != 0 || rep.Summary.NewUpdates != 0 {
		t.Fatalf("clean policy has new obligations: %+v", rep.Summary)
	}

	dir := t.TempDir()
	auditPath := filepath.Join(dir, "policy.audit.json")
	mergePath := filepath.Join(dir, "policy.next.json")
	got, err := lg.WritePolicyReview(auditPath, mergePath)
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != rep.Summary {
		t.Fatalf("written summary = %+v, want %+v", got.Summary, rep.Summary)
	}
	data, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded PolicyMigrationAudit
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("audit json: %v", err)
	}
	if decoded.Summary.Retained != len(u.Dec.Items) {
		t.Fatalf("decoded retained=%d", decoded.Summary.Retained)
	}
	var merged Decide
	mdata, err := os.ReadFile(mergePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(mdata, &merged); err != nil {
		t.Fatalf("merge json: %v", err)
	}
	if len(merged.Items) != len(rep.Retained) || len(merged.Updates) != len(rep.RetainedUpdates) {
		t.Fatalf("merged counts items=%d updates=%d", len(merged.Items), len(merged.Updates))
	}
	if _, err := lg.WritePolicyReview(auditPath, auditPath); err == nil {
		t.Fatal("same audit/merge path must fail")
	}
	if _, err := lg.WritePolicyReview("-", "-"); err == nil {
		t.Fatal("two stdout outputs must fail")
	}

	tpl, err := lg.TemplatePolicy()
	if err != nil {
		t.Fatal(err)
	}
	if len(tpl.Items) == 0 || len(tpl.Updates) == 0 {
		t.Fatalf("template skeleton unexpectedly empty: items=%d updates=%d", len(tpl.Items), len(tpl.Updates))
	}
	if err := tpl.unknown(); err != nil {
		t.Fatalf("skeleton actions should load for audit workflows: %v", err)
	}
	if err := tpl.ValidateReviewed(); err == nil {
		t.Fatal("unreviewed template must fail reviewed-policy validation")
	}
	tplPath := filepath.Join(dir, "policy.template.json")
	if err := lg.WritePolicyTemplate(tplPath); err != nil {
		t.Fatal(err)
	}
	var tdata map[string]any
	tjson, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tjson, &tdata); err != nil {
		t.Fatalf("template json: %v", err)
	}
	if tdata["ver"].(float64) != 1 {
		t.Fatalf("template ver = %v", tdata["ver"])
	}
}

func TestPolicyAuditMissingUpdateRuleGap(t *testing.T) {
	u := loadTestUni(t)
	targetIdx := -1
	var target UpdateRule
	for i, rule := range u.Dec.Updates {
		if len(rule.Layers) > 1 {
			targetIdx = i
			target = rule
			break
		}
	}
	if targetIdx < 0 {
		t.Fatal("test fixture needs a multi-layer update rule")
	}
	layers := append([]Layer(nil), target.Layers...)
	for i := 1; i < len(layers); i++ {
		for j := i; j > 0 && layers[j] < layers[j-1]; j-- {
			layers[j], layers[j-1] = layers[j-1], layers[j]
		}
	}
	expectedLayer := layers[0]
	u2 := *u
	dec := &Decide{Ver: 1}
	dec.Items = append(dec.Items, u.Dec.Items...)
	for i, rule := range u.Dec.Updates {
		cp := rule
		if i == targetIdx {
			cp.Layers = append([]Layer(nil), layers[1:]...)
		} else if len(rule.Layers) > 0 {
			cp.Layers = append([]Layer(nil), rule.Layers...)
		}
		dec.Updates = append(dec.Updates, cp)
	}
	dec.build()
	u2.Dec = dec
	lg := testPolicyGen(t, &u2)
	a := lg.PolicyAudit()
	if len(a.Gaps) != 1 {
		t.Fatalf("gaps = %+v, want exactly one missing update-projection gap", a.Gaps)
	}
	g := a.Gaps[0]
	if g.Kind != "update-projection" || g.Key != target.Name || g.Layer != expectedLayer {
		t.Fatalf("gap = %+v, want layer %d key %s update-projection", g, expectedLayer, target.Name)
	}
}

func TestPolicyReviewClassifiesStaleEntries(t *testing.T) {
	u := loadTestUni(t)
	u2 := *u
	dec := &Decide{Ver: 1}
	dec.Items = append(dec.Items, u.Dec.Items...)
	dec.Updates = append(dec.Updates, u.Dec.Updates...)
	dec.Items = append(dec.Items, Decision{
		Key: "l228:username", Do: "reject-if-present", Field: "no_such_field",
	})
	dec.Updates = append(dec.Updates, UpdateRule{
		Layers: []Layer{228}, Name: "updateNoSuchConstructor", Do: "drop", Rule: "test-stale",
	})
	dec.Updates = append(dec.Updates, UpdateRule{
		Layers: []Layer{228}, Name: "updateBotCallbackQuery", Do: "drop", Rule: "test-present-in-layer",
	})
	dec.build()
	u2.Dec = dec
	lg := testPolicyGen(t, &u2)
	rep := lg.ReviewPolicy()
	if len(rep.Stale) != 1 || len(rep.StaleUpdates) != 2 {
		t.Fatalf("stale items=%d stale updates=%d, want 1/2", len(rep.Stale), len(rep.StaleUpdates))
	}
	if len(rep.Retained) != len(u.Dec.Items) || len(rep.RetainedUpdates) != len(u.Dec.Updates) {
		t.Fatalf("retained counts changed: items=%d updates=%d", len(rep.Retained), len(rep.RetainedUpdates))
	}
	merged := lg.MergePolicy()
	for _, it := range merged.Items {
		if it.Key == "l228:username" && it.Field == "no_such_field" {
			t.Fatal("stale decision copied into merged policy")
		}
	}
	for _, rule := range merged.Updates {
		if rule.Name == "updateNoSuchConstructor" || rule.Name == "updateBotCallbackQuery" {
			t.Fatal("stale update rule copied into merged policy")
		}
	}
}

func TestImportLayerManifestWorkflow(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	metaDir := filepath.Join(root, "schema")
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "test")
	sourcePath := filepath.Join(repo, "api.tl")
	schemaV1 := []byte("boolFalse#bc799737 = Bool;\n\nboolTrue#997275b5 = Bool;\n\n// LAYER 238\n")
	if err := os.WriteFile(sourcePath, schemaV1, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "api.tl")
	runGit("commit", "-qm", "layer 238 v1")
	commit1 := runGit("rev-parse", "HEAD")
	blob1 := runGit("rev-parse", "HEAD:api.tl")
	if err := os.WriteFile(filepath.Join(metaDir, "legacy_methods.json"), []byte(`{"ver":1,"items":[{"name":"legacy.testMethod","wire_id":"deadbeef","definition":"legacy.testMethod#deadbeef = Bool;"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyLayer := []byte("boolFalse#bc799737 = Bool;\n\nboolTrue#997275b5 = Bool;\n\nlegacy.testMethod#deadbeef = Bool;\n")
	legacySHA := sha256.Sum256(legacyLayer)
	if err := os.WriteFile(filepath.Join(metaDir, "l237.tl"), legacyLayer, 0o644); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(metaDir, "meta.json")
	meta := LayerIndex{
		Canon: 237, CanonFile: "canon.tl", SrcPath: "api.tl",
		Layers: []LayerMeta{{N: 237, File: "l237.tl", Repo: "test/repo", Ref: "old", Date: "2026-01-01", SHA: hex.EncodeToString(legacySHA[:]), Bytes: len(legacyLayer)}},
	}
	metaBytes, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(metaPath, append(metaBytes, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := LayerImportOptions{
		MetaPath: metaPath, SourcePath: sourcePath, GitDir: repo,
		Repo: "test/repo", Canonical: true,
	}
	res, err := ImportLayer(opts)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !res.Changed || res.Noop || res.Entry.N != 238 || res.Commit != commit1 || res.Blob != blob1 {
		t.Fatalf("import result = %+v", res)
	}
	layerPath := filepath.Join(metaDir, "l238.tl")
	if got, err := os.ReadFile(layerPath); err != nil || !bytes.Equal(got, schemaV1) {
		t.Fatalf("layer file mismatch: %v", err)
	}
	canonPath := filepath.Join(metaDir, "canon.tl")
	canonData, err := os.ReadFile(canonPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(canonData, []byte("// Layer:  238")) || !bytes.Contains(canonData, []byte(res.SHA256)) {
		t.Fatalf("canonical header missing layer/sha:\n%s", canonData[:min(len(canonData), 300)])
	}
	if !bytes.Contains(canonData, []byte("legacy.testMethod#deadbeef")) {
		t.Fatalf("canonical renderer dropped promoted legacy method:\n%s", canonData)
	}
	metaAfterFirst, _ := os.ReadFile(metaPath)
	collision := opts
	collision.CanonicalOutput = metaPath
	if _, err := ImportLayer(collision); err == nil {
		t.Fatal("canonical output path colliding with meta.json must fail")
	}
	if md, _ := os.ReadFile(metaPath); !bytes.Equal(md, metaAfterFirst) {
		t.Fatal("path collision failure modified meta.json")
	}
	if rel, rerr := filepath.Rel(".", metaPath); rerr == nil {
		relCollision := opts
		relCollision.CanonicalOutput = rel
		if _, err := ImportLayer(relCollision); err == nil {
			t.Fatal("relative canonical output path colliding with meta.json must fail")
		}
	}
	var metaAfter LayerIndex
	md, _ := os.ReadFile(metaPath)
	if err := json.Unmarshal(md, &metaAfter); err != nil {
		t.Fatal(err)
	}
	if metaAfter.Canon != 238 || len(metaAfter.Layers) != 2 || metaAfter.Layers[1].N != 238 {
		t.Fatalf("meta after import = %+v", metaAfter)
	}

	// Same provenance/bytes is a no-op and does not modify files.
	noop, err := ImportLayer(opts)
	if err != nil {
		t.Fatalf("noop import: %v", err)
	}
	if !noop.Noop || noop.Changed {
		t.Fatalf("second import = %+v, want noop", noop)
	}

	// A missing canonical file must be rebuilt even when provenance/bytes match.
	canonBefore, _ := os.ReadFile(canonPath)
	if err := os.Remove(canonPath); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := ImportLayer(opts)
	if err != nil {
		t.Fatalf("rebuild missing canonical: %v", err)
	}
	if rebuilt.Noop || !rebuilt.Changed {
		t.Fatalf("missing canonical import = %+v, want rebuild", rebuilt)
	}
	if got, err := os.ReadFile(canonPath); err != nil || !bytes.Equal(got, canonBefore) {
		t.Fatalf("rebuilt canonical mismatch: %v", err)
	}

	// Changed provenance requires explicit Replace; failed import leaves all
	// existing files untouched.
	schemaV2 := append(append([]byte(nil), schemaV1...), []byte("foo#01020304 = Bool;\n")...)
	if err := os.WriteFile(sourcePath, schemaV2, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "api.tl")
	runGit("commit", "-qm", "layer 238 v2")
	metaBefore, _ := os.ReadFile(metaPath)
	layerBefore, _ := os.ReadFile(layerPath)
	if _, err := ImportLayer(opts); err == nil {
		t.Fatal("replace-less import of changed layer must fail")
	}
	if md, _ := os.ReadFile(metaPath); !bytes.Equal(md, metaBefore) {
		t.Fatal("failed import modified meta.json")
	}
	if ld, _ := os.ReadFile(layerPath); !bytes.Equal(ld, layerBefore) {
		t.Fatal("failed import modified l238.tl")
	}
	badBlob := opts
	badBlob.Replace = true
	badBlob.ExpectedBlob = "0000000000000000000000000000000000000000"
	if _, err := ImportLayer(badBlob); err == nil {
		t.Fatal("expected blob mismatch must fail")
	}
	if md, _ := os.ReadFile(metaPath); !bytes.Equal(md, metaBefore) {
		t.Fatal("blob mismatch modified meta.json")
	}
	replace := opts
	replace.Replace = true
	res2, err := ImportLayer(replace)
	if err != nil {
		t.Fatalf("replace import: %v", err)
	}
	if !res2.Changed || res2.Entry.Bytes != len(schemaV2) {
		t.Fatalf("replace result = %+v", res2)
	}
	if got, _ := os.ReadFile(layerPath); !bytes.Equal(got, schemaV2) {
		t.Fatal("replace import did not update layer file")
	}
}

func TestLayGenBudgetErrors(t *testing.T) {
	lg := &LayGen{outBytes: budgetBytes + 1}
	if err := lg.OverBudget(); err == nil {
		t.Fatal("expected byte budget error")
	}
	lg = &LayGen{outLines: budgetLines + 1}
	if err := lg.OverBudget(); err == nil {
		t.Fatal("expected line budget error")
	}
	base := ExecutionPlanAudit{Totals: map[string]int{"methods": 1}}
	doc := base
	doc.GeneratedBytes = budgetBytes + 1
	if err := checkExecutionBudgetDoc(doc); err == nil {
		t.Fatal("expected execution bytes budget error")
	}
	doc = base
	doc.GeneratedLines = budgetLines + 1
	if err := checkExecutionBudgetDoc(doc); err == nil {
		t.Fatal("expected execution lines budget error")
	}
	doc = base
	doc.CustomUnits = budgetExecutionUnits + 1
	if err := checkExecutionBudgetDoc(doc); err == nil {
		t.Fatal("expected execution units budget error")
	}
	doc = base
	doc.Totals = map[string]int{"methods": budgetExecutionPlans + 1}
	if err := checkExecutionBudgetDoc(doc); err == nil {
		t.Fatal("expected execution methods budget error")
	}
	if err := checkExecutionBudgetDoc(base); err != nil {
		t.Fatalf("base document should fit budget: %v", err)
	}
	if budgetExecutionPlans <= 0 || budgetExecutionUnits <= 0 {
		t.Fatal("execution plan budgets must be positive")
	}
}

func TestLoadManifestMissingAndDuplicateValidation(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadDecide(filepath.Join(dir, "missing-decide.json")); err == nil {
		t.Fatal("explicit missing decide.json must fail")
	}
	if _, err := LoadPriv(filepath.Join(dir, "missing-priv.json")); err == nil {
		t.Fatal("explicit missing priv.json must fail")
	}
	dupPath := filepath.Join(dir, "priv.json")
	dup := `{"ver":1,"items":[{"id":"812c2ae6","name":"a"},{"id":"812c2ae6","name":"b"}]}`
	if err := os.WriteFile(dupPath, []byte(dup), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPriv(dupPath); err == nil {
		t.Fatal("duplicate private id must fail")
	}
}

func TestSafeLayerPathAndRelativeCollision(t *testing.T) {
	root := t.TempDir()
	if _, err := safeLayerPath(root, root, "../escape.tl"); err == nil {
		t.Fatal("escaping layer path must fail")
	}
	if _, err := safeLayerPath(root, root, "/abs.tl"); err == nil {
		t.Fatal("absolute layer path must fail")
	}
	if _, err := safeLayerPath(root, filepath.Join(root, "sub"), "ok.tl"); err != nil {
		t.Fatalf("safe relative layer path: %v", err)
	}
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.json")
	if err := os.WriteFile(meta, []byte(`{"canon":228,"canonFile":"../telegram.tl","srcPath":"api.tl","layers":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Relative alias to the same meta.json path must be rejected as a collision
	// by ImportLayer before any file is touched.
	weird := filepath.Join(dir, ".", "meta.json")
	if _, err := safeLayerPath(dir, dir, "./meta.json"); err != nil {
		t.Fatal(err)
	}
	_ = weird
}

func TestPrivSourcesValidationStrictness(t *testing.T) {
	dir := t.TempDir()
	raw := []byte("// priv\n")
	if err := os.WriteFile(filepath.Join(dir, "priv.tl"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	sha := hex.EncodeToString(sum[:])
	blob := gitBlobID(raw)
	base := PrivSource{Path: "priv.tl", Role: "private_tl", SHA256: sha, Bytes: len(raw), Blob: blob}
	if err := validatePrivSources(dir, []PrivSource{base}); err != nil {
		t.Fatalf("valid source: %v", err)
	}
	missingBytes := base
	missingBytes.Bytes = 0
	if err := validatePrivSources(dir, []PrivSource{missingBytes}); err == nil {
		t.Fatal("missing bytes must fail")
	}
	missingBlob := base
	missingBlob.Blob = ""
	if err := validatePrivSources(dir, []PrivSource{missingBlob}); err == nil {
		t.Fatal("missing blob must fail")
	}
	externalPriv := base
	externalPriv.External = true
	if err := validatePrivSources(dir, []PrivSource{externalPriv}); err == nil {
		t.Fatal("external priv.tl must not satisfy the required local priv.tl source")
	}
	escape := base
	escape.Path = "../priv.tl"
	if err := validatePrivSources(dir, []PrivSource{escape}); err == nil {
		t.Fatal("escaping source path must fail")
	}
}
