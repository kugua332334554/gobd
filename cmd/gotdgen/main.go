// Binary gotdgen generates go source code from TL schema.
package main

import (
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gotd/tl"

	"github.com/gotd/td/gen"
)

type formattedSource struct {
	Format bool
	Root   string
}

func (t formattedSource) WriteFile(name string, content []byte) error {
	out := content
	if t.Format {
		buf, err := format.Source(content)
		if err != nil {
			return err
		}
		out = buf
	}
	return os.WriteFile(filepath.Join(t.Root, name), out, 0o644)
}

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gotdgen: "+format+"\n", args...)
	os.Exit(2)
}

func flagWasSet(name string) bool {
	set := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func main() {
	schemaPath := flag.String("schema", "", "Path to .tl file")
	targetDir := flag.String("target", "td", "Path to target dir")
	packageName := flag.String("package", "td", "Target package name")
	performFormat := flag.Bool("format", true, "Perform code formatting")
	clean := flag.Bool("clean", false, "Clean generated files before generation")

	layersMeta := flag.String("layers-meta", "", "Path to layers meta.json")
	layersDecide := flag.String("layers-decide", "", "Path to layers decide.json")
	layersPriv := flag.String("layers-priv", "", "Path to layers priv.json")
	layersTarget := flag.String("layers-target", "", "Path to layer package dir")
	layersPackage := flag.String("layers-package", "layerx", "Layer package name")
	layersAudit := flag.String("layers-audit", "", "Path to audit json (or - for stdout)")
	layersOnly := flag.Bool("layers-only", false, "Skip canonical generation")
	policyTemplate := flag.String("layers-policy-template", "", "Write unresolved multi-layer policy skeleton to path (or - for stdout) and exit")
	policyAudit := flag.String("layers-policy-audit", "", "Write retained/stale/new policy migration report to path (or - for stdout) and exit")
	policyMerge := flag.String("layers-policy-merge", "", "Write retained plus unresolved skeleton policy to path (or - for stdout) and exit")
	tdPolicyTemplate := flag.String("layer-policy-template", "", "Alias for -layers-policy-template")
	tdPolicyAudit := flag.String("layer-policy-audit", "", "Alias for -layers-policy-audit")
	tdPolicyMerge := flag.String("layer-policy-merge", "", "Alias for -layers-policy-merge")
	layersImport := flag.String("layers-import", "", "Import a local layer .tl source into meta.json and exit")
	layersImportGitDir := flag.String("layers-import-git-dir", "", "Local upstream Git checkout used to verify commit:path provenance")
	layersImportCommit := flag.String("layers-import-commit", "", "Exact upstream commit for imported source (auto-discovered when empty)")
	layersImportBlob := flag.String("layers-import-blob", "", "Optional expected Git blob ID for imported source")
	layersImportRepo := flag.String("layers-import-repo", "", "Repository provenance owner/name for a new layer")
	layersImportDate := flag.String("layers-import-date", "", "Optional YYYY-MM-DD provenance date override")
	layersImportReplace := flag.Bool("layers-import-replace", false, "Explicitly replace different provenance/bytes for an existing layer")
	layersImportCanonical := flag.Bool("layers-import-canonical", true, "Select imported layer as canonical and rebuild canonical .tl")
	canonicalOutput := flag.String("canonical-schema-output", "", "Canonical .tl output path (default: meta.json canonFile)")
	planAudit := flag.String("layers-plan-audit", "", "Write deterministic execution-plan audit JSON (standalone when -layers-target is omitted, otherwise after generation; or - for stdout)")
	tdPlanAudit := flag.String("layer-plan-audit", "", "Alias for -layers-plan-audit")

	genOpts := gen.GeneratorOptions{}
	genOpts.RegisterFlags(flag.CommandLine)

	flag.Parse()
	pickPath := func(primary, alias, name string) string {
		if primary != "" && alias != "" && primary != alias {
			failf("conflicting %s flags", name)
		}
		if alias != "" {
			return alias
		}
		return primary
	}
	policyTemplatePath := pickPath(*policyTemplate, *tdPolicyTemplate, "policy template")
	policyAuditPath := pickPath(*policyAudit, *tdPolicyAudit, "policy audit")
	policyMergePath := pickPath(*policyMerge, *tdPolicyMerge, "policy merge")
	planAuditPath := pickPath(*planAudit, *tdPlanAudit, "plan audit")

	if policyTemplatePath != "" && (policyAuditPath != "" || policyMergePath != "") {
		failf("policy template cannot be combined with policy audit/merge")
	}
	policyMode := policyTemplatePath != "" || policyAuditPath != "" || policyMergePath != ""
	if policyMode && planAuditPath != "" {
		failf("policy template/audit/merge cannot be combined with -layers-plan-audit")
	}
	if flagWasSet("layers-import-canonical") && *layersImport == "" {
		failf("-layers-import-canonical requires -layers-import")
	}
	if *canonicalOutput != "" && *layersImport == "" {
		failf("-canonical-schema-output requires -layers-import")
	}
	if *layersAudit == "-" && planAuditPath == "-" {
		failf("-layers-audit and -layers-plan-audit cannot both write JSON to stdout")
	}
	if *layersAudit != "" && planAuditPath != "" && *layersAudit != "-" && planAuditPath != "-" {
		ap, aerr := filepath.Abs(*layersAudit)
		pp, perr := filepath.Abs(planAuditPath)
		if aerr == nil && perr == nil && ap == pp {
			failf("-layers-audit and -layers-plan-audit require different output paths")
		}
	}
	rejectSet := func(mode string, names ...string) {
		for _, name := range names {
			if flagWasSet(name) {
				failf("%s is standalone; do not combine it with -%s", mode, name)
			}
		}
	}
	if *layersImport != "" {
		if *layersMeta == "" {
			failf("-layers-import requires -layers-meta")
		}
		if policyMode || planAuditPath != "" || *layersAudit != "" || *layersDecide != "" || *layersPriv != "" {
			failf("-layers-import is a standalone workflow; do not combine it with generation/policy/audit flags")
		}
		rejectSet("-layers-import", "schema", "target", "package", "format", "clean", "layers-only", "layers-target", "layers-package")
		if *canonicalOutput != "" && !*layersImportCanonical {
			failf("-canonical-schema-output requires -layers-import-canonical=true")
		}
		res, err := gen.ImportLayer(gen.LayerImportOptions{
			MetaPath:        *layersMeta,
			SourcePath:      *layersImport,
			GitDir:          *layersImportGitDir,
			Commit:          *layersImportCommit,
			ExpectedBlob:    *layersImportBlob,
			Repo:            *layersImportRepo,
			Date:            *layersImportDate,
			Replace:         *layersImportReplace,
			Canonical:       *layersImportCanonical,
			CanonicalOutput: *canonicalOutput,
		})
		if err != nil {
			failf("import layer schema: %v", err)
		}
		state := "imported"
		if res.Noop {
			state = "unchanged"
		}
		fmt.Printf("Layer %d %s (%s, blob %s, sha256 %s)\n", res.Entry.N, state, res.Commit, res.Blob, res.SHA256)
		return
	}
	if *layersImportGitDir != "" || *layersImportCommit != "" || *layersImportBlob != "" ||
		*layersImportRepo != "" || *layersImportDate != "" || *layersImportReplace {
		failf("layer import options require -layers-import")
	}

	if policyMode {
		if *layersAudit != "" || *layersOnly || flagWasSet("schema") || flagWasSet("target") || flagWasSet("layers-target") || flagWasSet("layers-package") {
			failf("policy template/audit/merge is standalone; do not combine it with generation/target flags")
		}
		rejectSet("policy template/audit/merge", "package", "format", "clean")
		if *layersMeta == "" {
			failf("policy template/audit/merge requires -layers-meta")
		}
		if *layersPriv == "" {
			failf("policy template/audit/merge requires -layers-priv")
		}
		if (policyAuditPath != "" || policyMergePath != "") && *layersDecide == "" {
			failf("policy audit/merge requires -layers-decide")
		}
		decidePath := *layersDecide
		if policyTemplatePath != "" {
			// Template mode deliberately ignores existing decisions so it can
			// still run when decide.json is missing or mid-review.
			decidePath = ""
		}
		u, err := gen.LoadUni(*layersMeta, decidePath, *layersPriv)
		if err != nil {
			failf("load layer universe: %v", err)
		}
		lg := gen.NewPolicyLayGen(u)
		summaryOut := os.Stdout
		if policyTemplatePath == "-" || policyAuditPath == "-" || policyMergePath == "-" {
			summaryOut = os.Stderr
		}
		if policyTemplatePath != "" {
			if err := lg.WritePolicyTemplate(policyTemplatePath); err != nil {
				failf("write policy template: %v", err)
			}
			tpl, err := lg.TemplatePolicy()
			if err != nil {
				failf("policy template: %v", err)
			}
			fmt.Fprintf(summaryOut, "Layer policy template complete: items=%d updates=%d\n", len(tpl.Items), len(tpl.Updates))
			return
		}
		report, err := lg.WritePolicyReview(policyAuditPath, policyMergePath)
		if err != nil {
			failf("audit layer policy: %v", err)
		}
		fmt.Fprintf(summaryOut, "Layer policy audit complete: retained=%d stale=%d new_items=%d retained_updates=%d stale_updates=%d new_updates=%d\n",
			report.Summary.Retained, report.Summary.Stale, report.Summary.NewItems,
			report.Summary.RetainedUpdates, report.Summary.StaleUpdates, report.Summary.NewUpdates)
		return
	}

	if *layersMeta != "" {
		if *layersTarget == "" && planAuditPath == "" {
			failf("-layers-meta requires -layers-target")
		}
		if *layersPriv == "" {
			failf("layers generation requires -layers-priv")
		}
	}
	if *layersTarget != "" && *layersMeta == "" {
		failf("-layers-target requires -layers-meta")
	}
	if *layersPriv != "" && *layersMeta == "" {
		failf("-layers-priv requires -layers-meta")
	}
	if *layersDecide != "" && *layersMeta == "" {
		failf("-layers-decide requires -layers-meta")
	}
	if *layersAudit != "" && *layersMeta == "" {
		failf("-layers-audit requires -layers-meta")
	}
	if planAuditPath != "" {
		if *layersMeta == "" {
			failf("-layers-plan-audit requires -layers-meta")
		}
		if *layersTarget == "" && *layersPriv == "" {
			failf("-layers-plan-audit requires -layers-priv")
		}
		if *layersTarget == "" && *layersAudit != "" {
			failf("-layers-audit requires -layers-target and cannot be combined with standalone -layers-plan-audit")
		}
	}
	if *schemaPath == "" {
		failf("no schema provided (-schema)")
	}
	f, err := os.Open(*schemaPath)
	if err != nil {
		failf("%v", err)
	}
	defer func() { _ = f.Close() }()

	schema, err := tl.Parse(f)
	if err != nil {
		failf("parse schema: %v", err)
	}
	if err := gen.InjectLegacyMethods(*schemaPath, schema); err != nil {
		failf("%v", err)
	}
	// Standalone execution-plan audit: when -layers-target is omitted, build
	// the generator in memory and emit the audit without touching tg/ or layerx/.
	if planAuditPath != "" && *layersTarget == "" {
		g, gerr := gen.NewGenerator(schema, genOpts)
		if gerr != nil {
			failf("%v", gerr)
		}
		u, uerr := gen.LoadUni(*layersMeta, *layersDecide, *layersPriv)
		if uerr != nil {
			failf("%v", uerr)
		}
		lg := gen.NewLayGen(g, u)
		lg.Formatted = *performFormat
		if merr := lg.Measure(*layersPackage); merr != nil {
			failf("%v", merr)
		}
		if berr := lg.CheckExecutionBudget(); berr != nil {
			failf("%v", berr)
		}
		if werr := lg.WritePlanAudit(planAuditPath); werr != nil {
			failf("%v", werr)
		}
		summaryOut := os.Stdout
		if planAuditPath == "-" {
			summaryOut = os.Stderr
		}
		doc := lg.ExecutionAudit()
		fmt.Fprintf(summaryOut, "Execution plan audit complete: mode=%s units=%d methods=%d bytes=%d lines=%d\n",
			doc.Mode, doc.CustomUnits, doc.Totals["methods"], doc.GeneratedBytes, doc.GeneratedLines)
		return
	}
	files, err := os.ReadDir(*targetDir)
	if err != nil && !os.IsNotExist(err) {
		failf("%v", err)
	}
	if os.IsNotExist(err) {
		if err := os.Mkdir(*targetDir, 0o750); err != nil {
			failf("%v", err)
		}
	}
	if *clean {
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			name := f.Name()
			if !strings.HasSuffix(name, "_gen.go") {
				continue
			}
			if !strings.HasPrefix(name, "tl_") {
				continue
			}
			if err := os.Remove(filepath.Join(*targetDir, name)); err != nil {
				failf("%v", err)
			}
		}
	}

	progress := os.Stdout
	if planAuditPath == "-" || *layersAudit == "-" {
		progress = os.Stderr
	}
	start := time.Now()
	fs := formattedSource{
		Root:   *targetDir,
		Format: *performFormat,
	}
	g, err := gen.NewGenerator(schema, genOpts)
	if err != nil {
		failf("%v", err)
	}
	collectInfoTime := time.Since(start)

	start = time.Now()
	if !*layersOnly {
		if err := g.WriteSource(fs, *packageName, gen.Template()); err != nil {
			failf("%v", err)
		}
	}
	writeTime := time.Since(start)

	fmt.Fprintf(progress, "Generation %s complete, collect time: %s, write time: %s\n",
		*packageName,
		collectInfoTime,
		writeTime,
	)

	if *layersMeta != "" {
		if *layersTarget == "" {
			failf("-layers-meta requires -layers-target")
		}
		if *layersPriv == "" {
			failf("layers generation requires -layers-priv")
		}
		start = time.Now()
		u, err := gen.LoadUni(*layersMeta, *layersDecide, *layersPriv)
		if err != nil {
			failf("%v", err)
		}
		lg := gen.NewLayGen(g, u)
		lg.Formatted = *performFormat
		fs := formattedSource{Root: *layersTarget, Format: *performFormat}
		if *layersAudit != "" && *layersAudit != "-" {
			// Write the policy diagnostic before Validate may abort generation.
			if err := lg.WriteAudit(*layersAudit); err != nil {
				failf("%v", err)
			}
		}
		if err := lg.Write(fs, *layersPackage); err != nil {
			failf("%v", err)
		}
		if err := lg.OverBudget(); err != nil {
			failf("%v", err)
		}
		if err := lg.CheckExecutionBudget(); err != nil {
			failf("%v", err)
		}
		if *layersAudit != "" {
			if err := lg.WriteAudit(*layersAudit); err != nil {
				failf("%v", err)
			}
		}
		if planAuditPath != "" {
			if err := lg.WritePlanAudit(planAuditPath); err != nil {
				failf("%v", err)
			}
		}
		fmt.Fprintf(progress, "Layers %d-%d complete, write time: %s\n",
			u.Layers[0].Meta.N, u.Layers[len(u.Layers)-1].Meta.N, time.Since(start))
	}
}
