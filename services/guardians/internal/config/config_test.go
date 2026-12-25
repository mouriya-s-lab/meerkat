package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// exampleRoot copies config.example into a temp dir, points omp.extension at the repo's plugin
// and applies edits (file -> old/new string replacements).
func exampleRoot(t *testing.T, edits map[string][2]string) string {
	t.Helper()
	src, err := filepath.Abs("../../../../config.example")
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := filepath.Abs("../../plugin/index.ts")
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(dst, "guardians/runtime.yaml")
	b, err := os.ReadFile(runtime)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "extension:") {
			lines[i] = "  extension: " + plugin
		}
	}
	if err := os.WriteFile(runtime, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, e := range edits {
		p := filepath.Join(dst, rel)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), e[0]) {
			t.Fatalf("%s does not contain %q", rel, e[0])
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(b), e[0], e[1], 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func TestLoadResolvesARelativeRoot(t *testing.T) {
	root := exampleRoot(t, map[string][2]string{
		"guardians/runtime.yaml": {"sessionsDir: /Users/mouriya/Ext/work/meerkat-guardians-local/sessions", "sessionsDir: state/sessions"},
	})
	t.Chdir(filepath.Dir(root))
	cfg, err := Load(filepath.Base(root))
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{"root": cfg.Root, "sessionsDir": cfg.Runtime.SessionsDir, "prompt": cfg.Guardians[0].Prompt} {
		if !filepath.IsAbs(p) {
			t.Errorf("%s = %q, want an absolute path", name, p)
		}
	}
}

func TestRepoLookupsIgnoreCaseAndSpace(t *testing.T) {
	root := exampleRoot(t, map[string][2]string{
		"guardians/routing.yaml": {"  - repo: mouriya-s-lab/meerkat-e2e-code", "  - repo: Mouriya-S-Lab/Meerkat-E2E-Code"},
		"guardians/bases.yaml":   {"    repo: mouriya-s-lab/meerkat-e2e-code", "    repo: MOURIYA-S-LAB/meerkat-e2e-code"},
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	const canonical = "mouriya-s-lab/meerkat-e2e-code"
	routes := cfg.RoutesFor(" MOURIYA-S-LAB/Meerkat-E2E-Code\t")
	if len(routes) != 1 || routes[0].Repo != canonical {
		t.Fatalf("RoutesFor = %+v, want the route of %s under its repos.yaml name", routes, canonical)
	}
	r := routes[0]
	if c, ok := cfg.Repos.CodeRepo(" Mouriya-S-Lab/MEERKAT-E2E-CODE "); !ok || c.Repo != canonical {
		t.Fatalf("CodeRepo = %+v %v", c, ok)
	}
	if !cfg.Repos.Readable("MOURIYA-S-LAB/MEERKAT-E2E-DESIGN") {
		t.Fatal("Readable rejects a design repo written in another case")
	}
	if _, ok := cfg.Base(BaseID(r.Guardian, canonical, r.Tiers.Simple)); !ok {
		t.Fatalf("no base %s; bases = %+v", BaseID(r.Guardian, canonical, r.Tiers.Simple), cfg.Bases)
	}
}

func TestLoadExample(t *testing.T) {
	root := exampleRoot(t, nil)
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Bases) != 2 {
		t.Fatalf("bases = %+v", cfg.Bases)
	}
	b := cfg.Bases[0]
	if b.ID != "product-opus.mouriya-s-lab__meerkat-e2e-code.futureppo-pool__minimax-m3.1-flash" || b.Branch != "main" {
		t.Fatalf("base = %+v", b)
	}
	g, ok := cfg.Guardian("product-opus")
	if !ok {
		t.Fatal("guardian missing")
	}
	if g.ToolsArg() != "read,grep,glob,meerkat_base_ready,meerkat_return_facts,meerkat_reply,meerkat_replace,meerkat_escalate" {
		t.Fatalf("tools = %s", g.ToolsArg())
	}
	if got := strings.Join(cfg.Goals.Query.Tools, ","); got != "meerkat_reply,meerkat_replace,meerkat_escalate" {
		t.Fatalf("query tools = %s", got)
	}
	if cfg.Project.Fields.Status.Options.InProgress != "In Progress" || cfg.Project.Fields.Agenda.Name != "Agenda" {
		t.Fatalf("project = %+v", cfg.Project)
	}
	qo, _, err := cfg.Goals.Query.Render(QueryVars{Issue: "o/c#3", IssueTitle: "T", IssueBody: "B", Question: "Q?", Tier: TierSimple})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"o/c#3", "T", "B", "Q?", "simple"} {
		if !strings.Contains(qo, want) {
			t.Fatalf("query opening lacks %q: %s", want, qo)
		}
	}
	if g.Prompt != filepath.Join(root, "guardians/omp/prompts/product-opus.md") {
		t.Fatalf("prompt = %s", g.Prompt)
	}
	opening, cont, err := cfg.Goals.Proxy.Render(ProxyVars{Seat: "S1", Agenda: "o/a#1", Repo: "o/r", Question: "Q?"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"S1", "o/a#1", "o/r", "Q?"} {
		if !strings.Contains(opening, want) {
			t.Fatalf("opening lacks %q: %s", want, opening)
		}
	}
	if !strings.Contains(cont, "meerkat_return_facts") {
		t.Fatalf("continue = %s", cont)
	}
	if !cfg.Repos.Readable("mouriya-s-lab/meerkat-e2e-design") || cfg.Repos.Readable("mouriya-s-lab/meerkat-e2e-agenda") {
		t.Fatal("Readable wrong")
	}
	if want := (LaunchLink{Base: "http://127.0.0.1:47591", Frontend: Frontend{Kind: "tern"}}); cfg.LaunchLink != want {
		t.Fatalf("launchLink = %+v, want %+v", cfg.LaunchLink, want)
	}
}

func TestLoadErrorsNameKeyPath(t *testing.T) {
	cases := []struct {
		name  string
		edits map[string][2]string
		want  string
	}{
		{
			"unknown key in list item",
			map[string][2]string{"guardians/bases.yaml": {"    branch: main\n", "    branch: main\n    brnach: dev\n"}},
			"guardians/bases.yaml: bases[0].brnach: unknown field",
		},
		{
			"unknown nested key",
			map[string][2]string{"guardians/runtime.yaml": {"  bin: omp\n", "  bin: omp\n  binary: omp\n"}},
			"guardians/runtime.yaml: omp.binary: unknown field",
		},
		{
			"missing required key",
			map[string][2]string{"guardians/bases.yaml": {"    branch: main\n", ""}},
			"guardians/bases.yaml: bases[0].branch: missing",
		},
		{
			"missing ready timeout",
			map[string][2]string{"guardians/runtime.yaml": {"  readyTimeoutSeconds: 120\n", ""}},
			"guardians/runtime.yaml: omp.readyTimeoutSeconds: missing",
		},
		{
			"zero exit grace",
			map[string][2]string{"guardians/runtime.yaml": {"exitGraceSeconds: 30", "exitGraceSeconds: 0"}},
			"guardians/runtime.yaml: omp.exitGraceSeconds: must be a positive integer, got 0",
		},
		{
			"zero proxy concurrency",
			map[string][2]string{"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentProxies: 0"}},
			"guardians/runtime.yaml: maxConcurrentProxies: must be a positive integer, got 0",
		},
		{
			"negative query concurrency",
			map[string][2]string{"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentQueries: -3"}},
			"guardians/runtime.yaml: maxConcurrentQueries: must be a positive integer, got -3",
		},
		{
			"null query concurrency",
			map[string][2]string{"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentQueries:"}},
			"guardians/runtime.yaml: maxConcurrentQueries: must be a positive integer, got 0",
		},
		{
			"missing shared key",
			map[string][2]string{"shared/repos.yaml": {"omp: []\n", ""}},
			"shared/repos.yaml: omp: missing",
		},
		{
			"missing session timeout",
			map[string][2]string{"guardians/runtime.yaml": {"sessionTimeoutSeconds: 1800\n", ""}},
			"guardians/runtime.yaml: sessionTimeoutSeconds: missing",
		},
		{
			"zero session timeout",
			map[string][2]string{"guardians/runtime.yaml": {"sessionTimeoutSeconds: 1800", "sessionTimeoutSeconds: 0"}},
			"guardians/runtime.yaml: sessionTimeoutSeconds: must be a positive integer, got 0",
		},
		{
			"negative project number",
			map[string][2]string{"shared/repos.yaml": {"number: 1", "number: -2"}},
			"shared/repos.yaml: agenda.project.number: must be a positive integer, got -2",
		},
		{
			"missing project number",
			map[string][2]string{"shared/repos.yaml": {", number: 1", ""}},
			"shared/repos.yaml: agenda.project.number: missing",
		},
		{
			"route tier without base",
			map[string][2]string{"guardians/routing.yaml": {"simple: futureppo-pool/minimax-m3.1-flash", "simple: openai/gpt-x"}},
			"guardians/routing.yaml: routes[0].tiers.simple: no base",
		},
		{
			"base repo not in repos.yaml",
			map[string][2]string{"guardians/bases.yaml": {"repo: mouriya-s-lab/meerkat-e2e-design", "repo: mouriya-s-lab/elsewhere"}},
			"guardians/bases.yaml: bases[1].repo: mouriya-s-lab/elsewhere is not listed",
		},
		{
			"unknown template field",
			map[string][2]string{"guardians/goals.yaml": {"{{.Question}}", "{{.Questoin}}"}},
			"guardians/goals.yaml: proxy.opening:",
		},
		{
			"wrong type",
			map[string][2]string{"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: two"}},
			"guardians/runtime.yaml: maxConcurrentWarmups:",
		},
		{
			"goal tool not a plugin tool",
			map[string][2]string{"guardians/goals.yaml": {"tools: [meerkat_reply, meerkat_replace, meerkat_escalate]", "tools: [meerkat_reply, meerkat_answer]"}},
			"guardians/goals.yaml: query.tools[1]: \"meerkat_answer\" is not a plugin tool",
		},
		{
			"missing project option",
			map[string][2]string{"shared/project.yaml": {", superseded: Superseded", ""}},
			"shared/project.yaml: fields.status.options.superseded: missing",
		},
		{
			"unknown project key",
			map[string][2]string{"shared/project.yaml": {"agenda:   { name: Agenda }", "agenda:   { name: Agenda, options: {} }"}},
			"shared/project.yaml: fields.agenda.options: unknown field",
		},
		{
			"missing launch link",
			map[string][2]string{"guardians/guardians.yaml": {"launchLink:\n  base: http://127.0.0.1:47591\n  frontend: { kind: tern }\n", ""}},
			"guardians/guardians.yaml: launchLink: missing",
		},
		{
			"launch link base not http(s)",
			map[string][2]string{"guardians/guardians.yaml": {"base: http://127.0.0.1:47591", "base: ftp://127.0.0.1:47599"}},
			`guardians/guardians.yaml: launchLink.base: "ftp://127.0.0.1:47599" is not an http(s) URL`,
		},
		{
			"missing launch link base",
			map[string][2]string{"guardians/guardians.yaml": {"  base: http://127.0.0.1:47591\n", ""}},
			"guardians/guardians.yaml: launchLink.base: missing",
		},
		{
			"empty launch link frontend kind",
			map[string][2]string{"guardians/guardians.yaml": {"{ kind: tern }", `{ kind: "" }`}},
			"guardians/guardians.yaml: launchLink.frontend.kind: missing",
		},
		{
			"unknown launch link key",
			map[string][2]string{"guardians/guardians.yaml": {"{ kind: tern }", "{ kind: tern, port: 1 }"}},
			"guardians/guardians.yaml: launchLink.frontend.port: unknown field",
		},
		{
			"empty omp extension item",
			map[string][2]string{"guardians/runtime.yaml": {"  readyTimeoutSeconds: 120\n", "  extensions: [\"  \"]\n  readyTimeoutSeconds: 120\n"}},
			"guardians/runtime.yaml: omp.extensions[0]: missing",
		},
		{
			"missing omp extension file",
			map[string][2]string{"guardians/runtime.yaml": {"  readyTimeoutSeconds: 120\n", "  extensions: [omp/missing-ext.ts]\n  readyTimeoutSeconds: 120\n"}},
			"guardians/runtime.yaml: omp.extensions[0]: file does not exist",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(exampleRoot(t, c.edits))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestLoadResolvesConcurrencyLimits(t *testing.T) {
	cases := []struct {
		name                     string
		suffix                   string
		wantProxies, wantQueries int
	}{
		{"omitted keys take the defaults", "", 8, 4},
		{"both keys set", "\nmaxConcurrentProxies: 2\nmaxConcurrentQueries: 1", 2, 1},
		{"one key set", "\nmaxConcurrentQueries: 16", 8, 16},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := exampleRoot(t, map[string][2]string{"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2" + c.suffix}})
			cfg, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if rt := cfg.Runtime; rt.MaxConcurrentProxies != c.wantProxies || rt.MaxConcurrentQueries != c.wantQueries {
				t.Fatalf("limits = proxies %d, queries %d; want %d, %d", rt.MaxConcurrentProxies, rt.MaxConcurrentQueries, c.wantProxies, c.wantQueries)
			}
		})
	}
}

const (
	secondGuardian = "  - id: product-gpt\n    description: d\n    prompt: omp/prompts/product-opus.md\n    tools: [read]\nlaunchLink:\n"
	secondBase     = "  - guardian: product-gpt\n    repo: mouriya-s-lab/meerkat-e2e-code\n    branch: main\n    models: [futureppo-pool/minimax-m3.1-flash]\n"
	designBase     = "  - guardian: product-opus\n    repo: mouriya-s-lab/meerkat-e2e-design\n"
	codeGuardian   = "    guardian: product-opus\n"
	designRoute    = "  - repo: mouriya-s-lab/meerkat-e2e-design\n"
	tiersLine      = "    tiers: { simple: futureppo-pool/minimax-m3.1-flash, complex: futureppo-pool/minimax-m3.1-flash }\n"
)

func routingEdits(withSecondGuardian, withSecondBase bool, routing [2]string) map[string][2]string {
	edits := map[string][2]string{"guardians/routing.yaml": routing}
	if withSecondGuardian {
		edits["guardians/guardians.yaml"] = [2]string{"launchLink:\n", secondGuardian}
	}
	if withSecondBase {
		edits["guardians/bases.yaml"] = [2]string{designBase, secondBase + designBase}
	}
	return edits
}

func TestLoadMultiGuardianRouting(t *testing.T) {
	const repo = "mouriya-s-lab/meerkat-e2e-code"
	cases := []struct {
		name    string
		edits   map[string][2]string
		wantIDs []string
	}{
		{"guardians list", routingEdits(true, true, [2]string{codeGuardian, "    guardians: [product-opus, product-gpt]\n"}), []string{"product-opus", "product-gpt"}},
		{"guardians list in reverse order", routingEdits(true, true, [2]string{codeGuardian, "    guardians: [product-gpt, product-opus]\n"}), []string{"product-gpt", "product-opus"}},
		{"single element list", routingEdits(false, false, [2]string{codeGuardian, "    guardians: [product-opus]\n"}), []string{"product-opus"}},
		{"guardian form", routingEdits(false, false, [2]string{codeGuardian, codeGuardian}), []string{"product-opus"}},
		{
			"the same repo in two routes with different guardians",
			routingEdits(true, true, [2]string{designRoute, "  - repo: " + repo + "\n    guardian: product-gpt\n" + tiersLine + designRoute}),
			[]string{"product-opus", "product-gpt"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Load(exampleRoot(t, c.edits))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range cfg.RoutesFor(repo) {
				if r.Repo != repo || r.Tiers.Simple != "futureppo-pool/minimax-m3.1-flash" || r.Tiers.Complex != "futureppo-pool/minimax-m3.1-flash" {
					t.Fatalf("route = %+v", r)
				}
				got = append(got, r.Guardian)
			}
			if strings.Join(got, ",") != strings.Join(c.wantIDs, ",") {
				t.Fatalf("guardians routing %s = %v, want %v", repo, got, c.wantIDs)
			}
			if d := cfg.RoutesFor("mouriya-s-lab/meerkat-e2e-design"); len(d) != 1 || d[0].Guardian != "product-opus" {
				t.Fatalf("design routes = %+v", d)
			}
		})
	}
}

func TestLoadMultiGuardianRoutingErrors(t *testing.T) {
	const repo = "mouriya-s-lab/meerkat-e2e-code"
	cases := []struct {
		name  string
		edits map[string][2]string
		want  string
	}{
		{
			"both guardian and guardians",
			routingEdits(false, false, [2]string{codeGuardian, codeGuardian + "    guardians: [product-opus]\n"}),
			"guardians/routing.yaml: routes[0].guardians: set either guardian or guardians, not both",
		},
		{
			"neither guardian nor guardians",
			routingEdits(false, false, [2]string{codeGuardian, ""}),
			"guardians/routing.yaml: routes[0].guardian: missing: set guardian or guardians",
		},
		{
			"empty guardians list",
			routingEdits(false, false, [2]string{codeGuardian, "    guardians: []\n"}),
			"guardians/routing.yaml: routes[0].guardians: missing",
		},
		{
			"empty guardian entry",
			routingEdits(false, false, [2]string{codeGuardian, "    guardians: [\"\"]\n"}),
			"guardians/routing.yaml: routes[0].guardians[0]: missing",
		},
		{
			"unknown guardian in the list",
			routingEdits(true, true, [2]string{codeGuardian, "    guardians: [product-opus, ghost]\n"}),
			`guardians/routing.yaml: routes[0].guardians[1]: unknown guardian "ghost"`,
		},
		{
			"unknown guardian in the single form",
			routingEdits(false, false, [2]string{codeGuardian, "    guardian: ghost\n"}),
			`guardians/routing.yaml: routes[0].guardian: unknown guardian "ghost"`,
		},
		{
			"a guardian repeated in the list",
			routingEdits(false, false, [2]string{codeGuardian, "    guardians: [product-opus, product-opus]\n"}),
			"guardians/routing.yaml: routes[0].guardians[1]: repo " + repo + " is routed to guardian product-opus more than once",
		},
		{
			"a repo and guardian pair repeated across routes",
			routingEdits(false, false, [2]string{designRoute, "  - repo: " + repo + "\n" + codeGuardian + tiersLine + designRoute}),
			"guardians/routing.yaml: routes[1].guardian: repo " + repo + " is routed to guardian product-opus more than once",
		},
		{
			"a pair repeated across a list and a route",
			routingEdits(true, true, [2]string{designRoute, "  - repo: " + repo + "\n    guardians: [product-opus, product-gpt]\n" + tiersLine + designRoute}),
			"guardians/routing.yaml: routes[1].guardians[0]: repo " + repo + " is routed to guardian product-opus more than once",
		},
		{
			"a listed guardian without a base for the simple tier",
			routingEdits(true, false, [2]string{codeGuardian, "    guardians: [product-opus, product-gpt]\n"}),
			"guardians/routing.yaml: routes[0].tiers.simple: no base in guardians/bases.yaml for guardian product-gpt, repo " + repo + ", model futureppo-pool/minimax-m3.1-flash",
		},
		{
			"a listed guardian without a base for the complex tier",
			routingEdits(true, false, [2]string{codeGuardian, "    guardians: [product-opus, product-gpt]\n"}),
			"guardians/routing.yaml: routes[0].tiers.complex: no base in guardians/bases.yaml for guardian product-gpt, repo " + repo + ", model futureppo-pool/minimax-m3.1-flash",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(exampleRoot(t, c.edits))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

const (
	agyModel     = "agy/gemini-4-neon:high"
	agyBlock     = "agy:\n  bin: agy\n  dataDir: agy-data\n  readyTimeoutSeconds: 60\n  exitGraceSeconds: 7\n  allowSummaryFallback: true\nmaxContinuePrompts:"
	codeModels   = "models: [futureppo-pool/minimax-m3.1-flash]\n    focus:"
	codeTiers    = "tiers: { simple: futureppo-pool/minimax-m3.1-flash, complex: futureppo-pool/minimax-m3.1-flash }"
	agyCodeBase  = "models: [" + agyModel + "]\n    focus:"
	agyCodeTiers = "tiers: { simple: " + agyModel + ", complex: " + agyModel + " }"
)

func TestLoadAgyBase(t *testing.T) {
	root := exampleRoot(t, map[string][2]string{
		"guardians/runtime.yaml": {"maxContinuePrompts:", agyBlock},
		"guardians/bases.yaml":   {codeModels, agyCodeBase},
		"guardians/routing.yaml": {codeTiers, agyCodeTiers},
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Runtime.Agy
	if a == nil || a.Bin != "agy" || a.DataDir != filepath.Join(root, "guardians", "agy-data") || a.ReadyTimeout().Seconds() != 60 || a.ExitGrace().Seconds() != 7 || !a.AllowSummaryFallback {
		t.Fatalf("agy = %+v", a)
	}
	id := BaseID("product-opus", "mouriya-s-lab/meerkat-e2e-code", agyModel)
	if b, ok := cfg.Base(id); !ok || b.Model != agyModel {
		t.Fatalf("base %s = %+v, %v", id, b, ok)
	}
	if r := cfg.RoutesFor("mouriya-s-lab/meerkat-e2e-code"); len(r) != 1 || r[0].Tiers.Simple != agyModel {
		t.Fatalf("routes = %+v", r)
	}
}

func TestLoadAgyErrors(t *testing.T) {
	id := BaseID("product-opus", "mouriya-s-lab/meerkat-e2e-code", agyModel)
	cases := []struct {
		name  string
		edits map[string][2]string
		want  string
	}{
		{
			"an agy base without the agy block",
			map[string][2]string{"guardians/bases.yaml": {codeModels, agyCodeBase}, "guardians/routing.yaml": {codeTiers, agyCodeTiers}},
			"guardians/runtime.yaml: agy: missing; base " + id + " runs " + agyModel,
		},
		{
			"an agy base of a guardian with a tool agy may not run",
			map[string][2]string{
				"guardians/runtime.yaml":   {"maxContinuePrompts:", agyBlock},
				"guardians/guardians.yaml": {"tools: [read, grep, glob]", "tools: [read, bash, edit]"},
				"guardians/bases.yaml":     {codeModels, agyCodeBase},
				"guardians/routing.yaml":   {codeTiers, agyCodeTiers},
			},
			"guardians/bases.yaml: bases[0].models[0]: guardian product-opus lists bash, edit; an agy base may use only the read-only built-ins read, grep, glob",
		},
		{
			"an agy model that is not agy/<modelId>[:<effort>]",
			map[string][2]string{
				"guardians/runtime.yaml": {"maxContinuePrompts:", agyBlock},
				"guardians/bases.yaml":   {codeModels, "models: [\"agy/:high\"]\n    focus:"},
			},
			`guardians/bases.yaml: bases[0].models[0]: model "agy/:high" is not agy/<modelId> or agy/<modelId>:<effort>`,
		},
		{
			"an agy block without its data dir",
			map[string][2]string{"guardians/runtime.yaml": {"maxContinuePrompts:", "agy:\n  bin: agy\n  readyTimeoutSeconds: 60\n  exitGraceSeconds: 7\nmaxContinuePrompts:"}},
			"guardians/runtime.yaml: agy.dataDir: missing",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(exampleRoot(t, c.edits))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestResolveRoute(t *testing.T) {
	tiers := func(simple, hard string) Tiers { return Tiers{Simple: simple, Complex: hard} }
	cfg := &Config{
		Bases: []Base{
			{ID: BaseID("a", "o/r", "m1")},
			{ID: BaseID("b", "o/r", "m1")},
			{ID: BaseID("b", "o/r", "m2")},
			{ID: BaseID("b", "o/other", "m1")},
		},
		Routes: []Route{
			{Repo: "o/r", Guardian: "a", Tiers: tiers("m1", "m3")},
			{Repo: "o/r", Guardian: "b", Tiers: tiers("m1", "m2")},
			{Repo: "o/other", Guardian: "b", Tiers: tiers("m1", "m1")},
		},
	}
	fixed := func(model string) func(Route) string { return func(Route) string { return model } }
	complexTier := func(r Route) string { return r.Tiers.Model(TierComplex) }
	cases := []struct {
		name      string
		repo      string
		guardian  string
		model     func(Route) string
		want      string
		wantFound bool
	}{
		{"explicit guardian routing the repo", "o/r", "b", fixed("m1"), "b", true},
		{"explicit guardian ignores the first match", "o/r", "b", fixed("m9"), "b", true},
		{"explicit guardian not routing the repo", "o/other", "a", fixed("m1"), "", false},
		{"explicit unknown guardian", "o/r", "ghost", fixed("m1"), "", false},
		{"repo case and space are ignored", " O/R ", "b", fixed("m1"), "b", true},
		{"unrouted repo", "o/none", "", fixed("m1"), "", false},
		{"unrouted repo with an explicit guardian", "o/none", "a", fixed("m1"), "", false},
		{"first guardian with a base for the model", "o/r", "", fixed("m1"), "a", true},
		{"a later guardian is the only one with a base for the model", "o/r", "", fixed("m2"), "b", true},
		{"no guardian has a base for the model: the first routing the repo", "o/r", "", fixed("m9"), "a", true},
		{"the tier model decides per route", "o/r", "", complexTier, "b", true},
		{"a single routed guardian", "o/other", "", fixed("m1"), "b", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, ok := cfg.ResolveRoute(c.repo, c.guardian, c.model)
			if ok != c.wantFound || r.Guardian != c.want {
				t.Fatalf("ResolveRoute(%q, %q) = %+v, %v; want guardian %q found %v", c.repo, c.guardian, r, ok, c.want, c.wantFound)
			}
		})
	}
}

func TestBaseID(t *testing.T) {
	got := BaseID("product-opus", "owner/name", "ollama/qwen3:8b")
	if got != "product-opus.owner__name.ollama__qwen3_8b" {
		t.Fatal(got)
	}
}

func TestLoadOMPExtensions(t *testing.T) {
	omitted, err := Load(exampleRoot(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(omitted.Runtime.OMP.Extensions) != 0 {
		t.Fatalf("omitted extensions = %q, want empty", omitted.Runtime.OMP.Extensions)
	}

	hostExt := filepath.Join(t.TempDir(), "omp-pool-router.ts")
	if err := os.WriteFile(hostExt, []byte("export default () => {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := exampleRoot(t, map[string][2]string{
		"guardians/runtime.yaml": {
			"  readyTimeoutSeconds: 120\n",
			"  extensions:\n    - " + hostExt + "\n    - omp/extra.ts\n  readyTimeoutSeconds: 120\n",
		},
	})
	relExt := filepath.Join(root, "guardians", "omp", "extra.ts")
	if err := os.MkdirAll(filepath.Dir(relExt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(relExt, []byte("export default () => {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{hostExt, relExt}
	if !slices.Equal(cfg.Runtime.OMP.Extensions, want) {
		t.Fatalf("extensions = %q, want %q", cfg.Runtime.OMP.Extensions, want)
	}
}

func TestLoadIncrementalDefaultsAndOverrides(t *testing.T) {
	omitted, err := Load(exampleRoot(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	inc := omitted.Runtime.IncrementalConfig()
	if inc.RewarmPolicy != RewarmManual || inc.ReloadRatioThreshold != 0.35 || inc.ReloadWindowSize != 5 || inc.MaxChangedFiles != 200 || inc.AutoRewarmCooldownSeconds != 300 {
		t.Fatalf("omitted incremental = %+v", inc)
	}

	root := exampleRoot(t, map[string][2]string{
		"guardians/runtime.yaml": {
			"maxConcurrentWarmups: 2",
			"maxConcurrentWarmups: 2\nincremental:\n  rewarmPolicy: auto\n  reloadRatioThreshold: 0.5\n  reloadWindowSize: 8\n  maxChangedFiles: 120\n  autoRewarmCooldownSeconds: 60",
		},
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	inc = cfg.Runtime.IncrementalConfig()
	if inc.RewarmPolicy != RewarmAuto || inc.ReloadRatioThreshold != 0.5 || inc.ReloadWindowSize != 8 || inc.MaxChangedFiles != 120 || inc.AutoRewarmCooldownSeconds != 60 {
		t.Fatalf("configured incremental = %+v", inc)
	}
}

func TestLoadIncrementalValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		block string
		want  string
	}{
		{"invalid rewarm policy", "\nincremental:\n  rewarmPolicy: always", "guardians/runtime.yaml: incremental.rewarmPolicy: must be manual or auto"},
		{"zero reload ratio threshold", "\nincremental:\n  reloadRatioThreshold: 0", "guardians/runtime.yaml: incremental.reloadRatioThreshold: must be a positive number"},
		{"negative reload ratio threshold", "\nincremental:\n  reloadRatioThreshold: -0.2", "guardians/runtime.yaml: incremental.reloadRatioThreshold: must be a positive number"},
		{"zero reload window size", "\nincremental:\n  reloadWindowSize: 0", "guardians/runtime.yaml: incremental.reloadWindowSize: must be a positive integer"},
		{"zero max changed files", "\nincremental:\n  maxChangedFiles: 0", "guardians/runtime.yaml: incremental.maxChangedFiles: must be a positive integer"},
		{"zero auto rewarm cooldown", "\nincremental:\n  autoRewarmCooldownSeconds: 0", "guardians/runtime.yaml: incremental.autoRewarmCooldownSeconds: must be a positive integer"},
		{"unknown incremental key", "\nincremental:\n  bogus: 1", "guardians/runtime.yaml: incremental.bogus: unknown field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := exampleRoot(t, map[string][2]string{
				"guardians/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2" + c.block},
			})
			_, err := Load(root)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}
