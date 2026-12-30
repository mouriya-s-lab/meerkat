package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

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
	runtime := filepath.Join(dst, "qa/runtime.yaml")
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
		"qa/runtime.yaml": {"sessionsDir: /Users/mouriya/Ext/work/meerkat-qa-local/sessions", "sessionsDir: state/sessions"},
	})
	t.Chdir(filepath.Dir(root))
	cfg, err := Load(filepath.Base(root))
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{"root": cfg.Root, "sessionsDir": cfg.Runtime.SessionsDir, "prompt": cfg.Agents[0].Prompt} {
		if !filepath.IsAbs(p) {
			t.Errorf("%s = %q, want an absolute path", name, p)
		}
	}
}

func TestRepoLookupsIgnoreCaseAndSpace(t *testing.T) {
	root := exampleRoot(t, map[string][2]string{
		"qa/routing.yaml":  {"  - repo: mouriya-s-lab/meerkat-e2e-code", "  - repo: Mouriya-S-Lab/Meerkat-E2E-Code"},
		"qa/prewarms.yaml": {"    repo: mouriya-s-lab/meerkat-e2e-code", "    repo: MOURIYA-S-LAB/meerkat-e2e-code"},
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
	if _, ok := cfg.Prewarm(PrewarmID(r.Agent, canonical, r.Tiers.Simple)); !ok {
		t.Fatalf("no prewarm %s; prewarms = %+v", PrewarmID(r.Agent, canonical, r.Tiers.Simple), cfg.Prewarms)
	}
}

func TestLoadExample(t *testing.T) {
	root := exampleRoot(t, nil)
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Prewarms) != 2 {
		t.Fatalf("prewarms = %+v", cfg.Prewarms)
	}
	p := cfg.Prewarms[0]
	if p.ID != "product-opus.mouriya-s-lab__meerkat-e2e-code.futureppo-pool__minimax-m3.1-flash" || p.Branch != "main" {
		t.Fatalf("prewarm = %+v", p)
	}
	a, ok := cfg.Agent("product-opus")
	if !ok {
		t.Fatal("agent missing")
	}
	if a.ToolsArg() != "read,grep,glob,meerkat_prewarm_ready,meerkat_return_facts,meerkat_reply,meerkat_replace,meerkat_escalate" {
		t.Fatalf("tools = %s", a.ToolsArg())
	}
	if got := strings.Join(cfg.Goals.Question.CompletionTools, ","); got != "meerkat_reply,meerkat_replace,meerkat_escalate" {
		t.Fatalf("question completionTools = %s", got)
	}
	if cfg.Project.Fields.Status.Options.InProgress != "In Progress" || cfg.Project.Fields.Agenda.Name != "Agenda" ||
		cfg.Project.Fields.Kind.Options.User != "User" || cfg.Project.Fields.Kind.Options.Proposal != "Proposal" ||
		cfg.Project.Fields.Proposer.Options.User != "User" || cfg.Project.Fields.Proposer.Options.QA != "QA" {
		t.Fatalf("project = %+v", cfg.Project)
	}
	qo, _, err := cfg.Goals.Question.Render(QuestionVars{Issue: "o/c#3", IssueTitle: "T", IssueBody: "B", Question: "Q?", Tier: TierSimple})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"o/c#3", "T", "B", "Q?", "simple"} {
		if !strings.Contains(qo, want) {
			t.Fatalf("question opening lacks %q: %s", want, qo)
		}
	}
	if a.Prompt != filepath.Join(root, "qa/omp/prompts/product-opus.md") {
		t.Fatalf("prompt = %s", a.Prompt)
	}
	opening, cont, err := cfg.Goals.Lookup.Render(LookupVars{Seat: "S1", Agenda: "o/a#1", Repo: "o/r", Question: "Q?"})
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
			map[string][2]string{"qa/prewarms.yaml": {"    branch: main\n", "    branch: main\n    brnach: dev\n"}},
			"qa/prewarms.yaml: prewarms[0].brnach: unknown field",
		},
		{
			"unknown nested key",
			map[string][2]string{"qa/runtime.yaml": {"  bin: omp\n", "  bin: omp\n  binary: omp\n"}},
			"qa/runtime.yaml: omp.binary: unknown field",
		},
		{
			"missing required key",
			map[string][2]string{"qa/prewarms.yaml": {"    branch: main\n", ""}},
			"qa/prewarms.yaml: prewarms[0].branch: missing",
		},
		{
			"missing ready timeout",
			map[string][2]string{"qa/runtime.yaml": {"  readyTimeoutSeconds: 120\n", ""}},
			"qa/runtime.yaml: omp.readyTimeoutSeconds: missing",
		},
		{
			"zero exit grace",
			map[string][2]string{"qa/runtime.yaml": {"exitGraceSeconds: 30", "exitGraceSeconds: 0"}},
			"qa/runtime.yaml: omp.exitGraceSeconds: must be a positive integer, got 0",
		},
		{
			"zero lookup concurrency",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentLookups: 0"}},
			"qa/runtime.yaml: maxConcurrentLookups: must be a positive integer, got 0",
		},
		{
			"negative question concurrency",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentQuestions: -3"}},
			"qa/runtime.yaml: maxConcurrentQuestions: must be a positive integer, got -3",
		},
		{
			"null question concurrency",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentQuestions:"}},
			"qa/runtime.yaml: maxConcurrentQuestions: must be a positive integer, got 0",
		},
		{
			"missing shared key",
			map[string][2]string{"shared/repos.yaml": {"omp: []\n", ""}},
			"shared/repos.yaml: omp: missing",
		},
		{
			"missing session timeout",
			map[string][2]string{"qa/runtime.yaml": {"sessionTimeoutSeconds: 1800\n", ""}},
			"qa/runtime.yaml: sessionTimeoutSeconds: missing",
		},
		{
			"zero session timeout",
			map[string][2]string{"qa/runtime.yaml": {"sessionTimeoutSeconds: 1800", "sessionTimeoutSeconds: 0"}},
			"qa/runtime.yaml: sessionTimeoutSeconds: must be a positive integer, got 0",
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
			"route tier without prewarm",
			map[string][2]string{"qa/routing.yaml": {"simple: futureppo-pool/minimax-m3.1-flash", "simple: openai/gpt-x"}},
			"qa/routing.yaml: routes[0].tiers.simple: no prewarm",
		},
		{
			"prewarm repo not in repos.yaml",
			map[string][2]string{"qa/prewarms.yaml": {"repo: mouriya-s-lab/meerkat-e2e-design", "repo: mouriya-s-lab/elsewhere"}},
			"qa/prewarms.yaml: prewarms[1].repo: mouriya-s-lab/elsewhere is not listed",
		},
		{
			"unknown template field",
			map[string][2]string{"qa/goals.yaml": {"{{.Question}}", "{{.Questoin}}"}},
			"qa/goals.yaml: lookup.opening:",
		},
		{
			"wrong type",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: two"}},
			"qa/runtime.yaml: maxConcurrentWarmups:",
		},
		{
			"completion tool not a plugin tool",
			map[string][2]string{"qa/goals.yaml": {"completionTools: [meerkat_reply, meerkat_replace, meerkat_escalate]", "completionTools: [meerkat_reply, meerkat_answer]"}},
			"qa/goals.yaml: question.completionTools[1]: \"meerkat_answer\" is not a plugin tool",
		},
		{
			"legacy completion tool name rejected",
			map[string][2]string{"qa/goals.yaml": {"completionTools: [meerkat_prewarm_ready]", "completionTools: [meerkat_" + "base_ready]"}},
			"qa/goals.yaml: prewarm.completionTools[0]:",
		},
		{
			"legacy tools key in goals.yaml rejected",
			map[string][2]string{"qa/goals.yaml": {"completionTools: [meerkat_prewarm_ready]", "tools: [meerkat_prewarm_ready]"}},
			"qa/goals.yaml: prewarm.tools: unknown field",
		},
		{
			"legacy block key in goals.yaml rejected",
			map[string][2]string{"qa/goals.yaml": {"prewarm:\n", "base:\n"}},
			"qa/goals.yaml: base: unknown field",
		},
		{
			"legacy top-level key in qa.yaml rejected",
			map[string][2]string{"qa/qa.yaml": {"agents:\n", "guard" + "ians:\n"}},
			"qa/qa.yaml:",
		},
		{
			"legacy top-level key in prewarms.yaml rejected",
			map[string][2]string{"qa/prewarms.yaml": {"prewarms:\n", "bases:\n"}},
			"qa/prewarms.yaml: bases: unknown field",
		},
		{
			"legacy concurrency key in runtime.yaml rejected",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nmaxConcurrentProxies: 2"}},
			"qa/runtime.yaml: maxConcurrentProxies: unknown field",
		},
		{
			"legacy incremental key in runtime.yaml rejected",
			map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2\nincremental:\n  " + "reload" + "RatioThreshold: 0.4"}},
			"qa/runtime.yaml: incremental.",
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
			map[string][2]string{"qa/qa.yaml": {"launchLink:\n  base: http://127.0.0.1:47591\n  frontend: { kind: tern }\n", ""}},
			"qa/qa.yaml: launchLink: missing",
		},
		{
			"launch link base not http(s)",
			map[string][2]string{"qa/qa.yaml": {"base: http://127.0.0.1:47591", "base: ftp://127.0.0.1:47599"}},
			`qa/qa.yaml: launchLink.base: "ftp://127.0.0.1:47599" is not an http(s) URL`,
		},
		{
			"missing launch link base",
			map[string][2]string{"qa/qa.yaml": {"  base: http://127.0.0.1:47591\n", ""}},
			"qa/qa.yaml: launchLink.base: missing",
		},
		{
			"empty launch link frontend kind",
			map[string][2]string{"qa/qa.yaml": {"{ kind: tern }", `{ kind: "" }`}},
			"qa/qa.yaml: launchLink.frontend.kind: missing",
		},
		{
			"unknown launch link key",
			map[string][2]string{"qa/qa.yaml": {"{ kind: tern }", "{ kind: tern, port: 1 }"}},
			"qa/qa.yaml: launchLink.frontend.port: unknown field",
		},
		{
			"empty omp extension item",
			map[string][2]string{"qa/runtime.yaml": {"  readyTimeoutSeconds: 120\n", "  extensions: [\"  \"]\n  readyTimeoutSeconds: 120\n"}},
			"qa/runtime.yaml: omp.extensions[0]: missing",
		},
		{
			"missing omp extension file",
			map[string][2]string{"qa/runtime.yaml": {"  readyTimeoutSeconds: 120\n", "  extensions: [omp/missing-ext.ts]\n  readyTimeoutSeconds: 120\n"}},
			"qa/runtime.yaml: omp.extensions[0]: file does not exist",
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

func TestLoadRejectsUnknownQAYAMLFiles(t *testing.T) {
	root := exampleRoot(t, nil)
	if err := os.WriteFile(filepath.Join(root, "qa", "bases.yaml"), []byte("bases: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(root)
	if err == nil || !strings.Contains(err.Error(), "qa/bases.yaml: unknown configuration file") {
		t.Fatalf("Load with extra qa/bases.yaml = %v", err)
	}
}

func TestLoadResolvesConcurrencyLimits(t *testing.T) {
	cases := []struct {
		name                       string
		suffix                     string
		wantLookups, wantQuestions int
	}{
		{"omitted keys take the defaults", "", 8, 4},
		{"both keys set", "\nmaxConcurrentLookups: 2\nmaxConcurrentQuestions: 1", 2, 1},
		{"one key set", "\nmaxConcurrentQuestions: 16", 8, 16},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := exampleRoot(t, map[string][2]string{"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2" + c.suffix}})
			cfg, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			if rt := cfg.Runtime; rt.MaxConcurrentLookups != c.wantLookups || rt.MaxConcurrentQuestions != c.wantQuestions {
				t.Fatalf("limits = lookups %d, questions %d; want %d, %d", rt.MaxConcurrentLookups, rt.MaxConcurrentQuestions, c.wantLookups, c.wantQuestions)
			}
		})
	}
}

const (
	secondAgent   = "  - id: product-gpt\n    description: d\n    prompt: omp/prompts/product-opus.md\n    tools: [read]\nlaunchLink:\n"
	secondPrewarm = "  - agent: product-gpt\n    repo: mouriya-s-lab/meerkat-e2e-code\n    branch: main\n    models: [futureppo-pool/minimax-m3.1-flash]\n"
	designPrewarm = "  - agent: product-opus\n    repo: mouriya-s-lab/meerkat-e2e-design\n"
	codeAgent     = "    agent: product-opus\n"
	designRoute   = "  - repo: mouriya-s-lab/meerkat-e2e-design\n"
	tiersLine     = "    tiers: { simple: futureppo-pool/minimax-m3.1-flash, complex: futureppo-pool/minimax-m3.1-flash }\n"
)

func routingEdits(withSecondAgent, withSecondPrewarm bool, routing [2]string) map[string][2]string {
	edits := map[string][2]string{"qa/routing.yaml": routing}
	if withSecondAgent {
		edits["qa/qa.yaml"] = [2]string{"launchLink:\n", secondAgent}
	}
	if withSecondPrewarm {
		edits["qa/prewarms.yaml"] = [2]string{designPrewarm, secondPrewarm + designPrewarm}
	}
	return edits
}

func TestLoadMultiAgentRouting(t *testing.T) {
	const repo = "mouriya-s-lab/meerkat-e2e-code"
	cases := []struct {
		name    string
		edits   map[string][2]string
		wantIDs []string
	}{
		{"agents list", routingEdits(true, true, [2]string{codeAgent, "    agents: [product-opus, product-gpt]\n"}), []string{"product-opus", "product-gpt"}},
		{"agents list in reverse order", routingEdits(true, true, [2]string{codeAgent, "    agents: [product-gpt, product-opus]\n"}), []string{"product-gpt", "product-opus"}},
		{"single element list", routingEdits(false, false, [2]string{codeAgent, "    agents: [product-opus]\n"}), []string{"product-opus"}},
		{"agent form", routingEdits(false, false, [2]string{codeAgent, codeAgent}), []string{"product-opus"}},
		{
			"the same repo in two routes with different agents",
			routingEdits(true, true, [2]string{designRoute, "  - repo: " + repo + "\n    agent: product-gpt\n" + tiersLine + designRoute}),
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
				got = append(got, r.Agent)
			}
			if strings.Join(got, ",") != strings.Join(c.wantIDs, ",") {
				t.Fatalf("agents routing %s = %v, want %v", repo, got, c.wantIDs)
			}
			if d := cfg.RoutesFor("mouriya-s-lab/meerkat-e2e-design"); len(d) != 1 || d[0].Agent != "product-opus" {
				t.Fatalf("design routes = %+v", d)
			}
		})
	}
}

func TestLoadMultiAgentRoutingErrors(t *testing.T) {
	const repo = "mouriya-s-lab/meerkat-e2e-code"
	cases := []struct {
		name  string
		edits map[string][2]string
		want  string
	}{
		{
			"both agent and agents",
			routingEdits(false, false, [2]string{codeAgent, codeAgent + "    agents: [product-opus]\n"}),
			"qa/routing.yaml: routes[0].agents: set either agent or agents, not both",
		},
		{
			"neither agent nor agents",
			routingEdits(false, false, [2]string{codeAgent, ""}),
			"qa/routing.yaml: routes[0].agent: missing: set agent or agents",
		},
		{
			"empty agents list",
			routingEdits(false, false, [2]string{codeAgent, "    agents: []\n"}),
			"qa/routing.yaml: routes[0].agents: missing",
		},
		{
			"empty agent entry",
			routingEdits(false, false, [2]string{codeAgent, "    agents: [\"\"]\n"}),
			"qa/routing.yaml: routes[0].agents[0]: missing",
		},
		{
			"unknown agent in the list",
			routingEdits(true, true, [2]string{codeAgent, "    agents: [product-opus, ghost]\n"}),
			`qa/routing.yaml: routes[0].agents[1]: unknown agent "ghost"`,
		},
		{
			"unknown agent in the single form",
			routingEdits(false, false, [2]string{codeAgent, "    agent: ghost\n"}),
			`qa/routing.yaml: routes[0].agent: unknown agent "ghost"`,
		},
		{
			"an agent repeated in the list",
			routingEdits(false, false, [2]string{codeAgent, "    agents: [product-opus, product-opus]\n"}),
			"qa/routing.yaml: routes[0].agents[1]: repo " + repo + " is routed to agent product-opus more than once",
		},
		{
			"a repo and agent pair repeated across routes",
			routingEdits(false, false, [2]string{designRoute, "  - repo: " + repo + "\n" + codeAgent + tiersLine + designRoute}),
			"qa/routing.yaml: routes[1].agent: repo " + repo + " is routed to agent product-opus more than once",
		},
		{
			"a pair repeated across a list and a route",
			routingEdits(true, true, [2]string{designRoute, "  - repo: " + repo + "\n    agents: [product-opus, product-gpt]\n" + tiersLine + designRoute}),
			"qa/routing.yaml: routes[1].agents[0]: repo " + repo + " is routed to agent product-opus more than once",
		},
		{
			"a listed agent without a prewarm for the simple tier",
			routingEdits(true, false, [2]string{codeAgent, "    agents: [product-opus, product-gpt]\n"}),
			"qa/routing.yaml: routes[0].tiers.simple: no prewarm in qa/prewarms.yaml for agent product-gpt, repo " + repo + ", model futureppo-pool/minimax-m3.1-flash",
		},
		{
			"a listed agent without a prewarm for the complex tier",
			routingEdits(true, false, [2]string{codeAgent, "    agents: [product-opus, product-gpt]\n"}),
			"qa/routing.yaml: routes[0].tiers.complex: no prewarm in qa/prewarms.yaml for agent product-gpt, repo " + repo + ", model futureppo-pool/minimax-m3.1-flash",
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
	agyModel       = "agy/gemini-4-neon:high"
	agyBlock       = "agy:\n  bin: agy\n  dataDir: agy-data\n  readyTimeoutSeconds: 60\n  exitGraceSeconds: 7\n  allowSummaryFallback: true\nmaxContinuePrompts:"
	codeModels     = "models: [futureppo-pool/minimax-m3.1-flash]\n    focus:"
	codeTiers      = "tiers: { simple: futureppo-pool/minimax-m3.1-flash, complex: futureppo-pool/minimax-m3.1-flash }"
	agyCodePrewarm = "models: [" + agyModel + "]\n    focus:"
	agyCodeTiers   = "tiers: { simple: " + agyModel + ", complex: " + agyModel + " }"
)

func TestLoadAgyPrewarm(t *testing.T) {
	root := exampleRoot(t, map[string][2]string{
		"qa/runtime.yaml":  {"maxContinuePrompts:", agyBlock},
		"qa/prewarms.yaml": {codeModels, agyCodePrewarm},
		"qa/routing.yaml":  {codeTiers, agyCodeTiers},
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Runtime.Agy
	if a == nil || a.Bin != "agy" || a.DataDir != filepath.Join(root, "qa", "agy-data") || a.ReadyTimeout().Seconds() != 60 || a.ExitGrace().Seconds() != 7 || !a.AllowSummaryFallback {
		t.Fatalf("agy = %+v", a)
	}
	id := PrewarmID("product-opus", "mouriya-s-lab/meerkat-e2e-code", agyModel)
	if p, ok := cfg.Prewarm(id); !ok || p.Model != agyModel {
		t.Fatalf("prewarm %s = %+v, %v", id, p, ok)
	}
	if r := cfg.RoutesFor("mouriya-s-lab/meerkat-e2e-code"); len(r) != 1 || r[0].Tiers.Simple != agyModel {
		t.Fatalf("routes = %+v", r)
	}
}

func TestLoadAgyErrors(t *testing.T) {
	id := PrewarmID("product-opus", "mouriya-s-lab/meerkat-e2e-code", agyModel)
	cases := []struct {
		name  string
		edits map[string][2]string
		want  string
	}{
		{
			"an agy prewarm without the agy block",
			map[string][2]string{"qa/prewarms.yaml": {codeModels, agyCodePrewarm}, "qa/routing.yaml": {codeTiers, agyCodeTiers}},
			"qa/runtime.yaml: agy: missing; prewarm " + id + " runs " + agyModel,
		},
		{
			"an agy prewarm of an agent with a tool agy may not run",
			map[string][2]string{
				"qa/runtime.yaml":  {"maxContinuePrompts:", agyBlock},
				"qa/qa.yaml":       {"tools: [read, grep, glob]", "tools: [read, bash, edit]"},
				"qa/prewarms.yaml": {codeModels, agyCodePrewarm},
				"qa/routing.yaml":  {codeTiers, agyCodeTiers},
			},
			"qa/prewarms.yaml: prewarms[0].models[0]: agent product-opus lists bash, edit; an agy prewarm may use only the read-only built-ins read, grep, glob",
		},
		{
			"an agy model that is not agy/<modelId>[:<effort>]",
			map[string][2]string{
				"qa/runtime.yaml":  {"maxContinuePrompts:", agyBlock},
				"qa/prewarms.yaml": {codeModels, "models: [\"agy/:high\"]\n    focus:"},
			},
			`qa/prewarms.yaml: prewarms[0].models[0]: model "agy/:high" is not agy/<modelId> or agy/<modelId>:<effort>`,
		},
		{
			"an agy block without its data dir",
			map[string][2]string{"qa/runtime.yaml": {"maxContinuePrompts:", "agy:\n  bin: agy\n  readyTimeoutSeconds: 60\n  exitGraceSeconds: 7\nmaxContinuePrompts:"}},
			"qa/runtime.yaml: agy.dataDir: missing",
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
		Prewarms: []Prewarm{
			{ID: PrewarmID("a", "o/r", "m1")},
			{ID: PrewarmID("b", "o/r", "m1")},
			{ID: PrewarmID("b", "o/r", "m2")},
			{ID: PrewarmID("b", "o/other", "m1")},
		},
		Routes: []Route{
			{Repo: "o/r", Agent: "a", Tiers: tiers("m1", "m3")},
			{Repo: "o/r", Agent: "b", Tiers: tiers("m1", "m2")},
			{Repo: "o/other", Agent: "b", Tiers: tiers("m1", "m1")},
		},
	}
	fixed := func(model string) func(Route) string { return func(Route) string { return model } }
	complexTier := func(r Route) string { return r.Tiers.Model(TierComplex) }
	cases := []struct {
		name      string
		repo      string
		agent     string
		model     func(Route) string
		want      string
		wantFound bool
	}{
		{"explicit agent routing the repo", "o/r", "b", fixed("m1"), "b", true},
		{"explicit agent ignores the first match", "o/r", "b", fixed("m9"), "b", true},
		{"explicit agent not routing the repo", "o/other", "a", fixed("m1"), "", false},
		{"explicit unknown agent", "o/r", "ghost", fixed("m1"), "", false},
		{"repo case and space are ignored", " O/R ", "b", fixed("m1"), "b", true},
		{"unrouted repo", "o/none", "", fixed("m1"), "", false},
		{"unrouted repo with an explicit agent", "o/none", "a", fixed("m1"), "", false},
		{"first agent with a prewarm for the model", "o/r", "", fixed("m1"), "a", true},
		{"a later agent is the only one with a prewarm for the model", "o/r", "", fixed("m2"), "b", true},
		{"no agent has a prewarm for the model: the first routing the repo", "o/r", "", fixed("m9"), "a", true},
		{"the tier model decides per route", "o/r", "", complexTier, "b", true},
		{"a single routed agent", "o/other", "", fixed("m1"), "b", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, ok := cfg.ResolveRoute(c.repo, c.agent, c.model)
			if ok != c.wantFound || r.Agent != c.want {
				t.Fatalf("ResolveRoute(%q, %q) = %+v, %v; want agent %q found %v", c.repo, c.agent, r, ok, c.want, c.wantFound)
			}
		})
	}
}

func TestPrewarmID(t *testing.T) {
	got := PrewarmID("product-opus", "owner/name", "ollama/qwen3:8b")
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
		"qa/runtime.yaml": {
			"  readyTimeoutSeconds: 120\n",
			"  extensions:\n    - " + hostExt + "\n    - omp/extra.ts\n  readyTimeoutSeconds: 120\n",
		},
	})
	relExt := filepath.Join(root, "qa", "omp", "extra.ts")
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
	if inc.RewarmPolicy != RewarmManual || inc.ForkReadRatioThreshold != 0.35 || inc.ForkReadWindowSize != 5 || inc.MaxChangedFiles != 200 || inc.AutoRewarmCooldownSeconds != 300 {
		t.Fatalf("omitted incremental = %+v", inc)
	}

	root := exampleRoot(t, map[string][2]string{
		"qa/runtime.yaml": {
			"maxConcurrentWarmups: 2",
			"maxConcurrentWarmups: 2\nincremental:\n  rewarmPolicy: auto\n  forkReadRatioThreshold: 0.5\n  forkReadWindowSize: 8\n  maxChangedFiles: 120\n  autoRewarmCooldownSeconds: 60",
		},
	})
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	inc = cfg.Runtime.IncrementalConfig()
	if inc.RewarmPolicy != RewarmAuto || inc.ForkReadRatioThreshold != 0.5 || inc.ForkReadWindowSize != 8 || inc.MaxChangedFiles != 120 || inc.AutoRewarmCooldownSeconds != 60 {
		t.Fatalf("configured incremental = %+v", inc)
	}
}

func TestLoadIncrementalValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		block string
		want  string
	}{
		{"invalid rewarm policy", "\nincremental:\n  rewarmPolicy: always", "qa/runtime.yaml: incremental.rewarmPolicy: must be manual or auto"},
		{"zero fork read ratio threshold", "\nincremental:\n  forkReadRatioThreshold: 0", "qa/runtime.yaml: incremental.forkReadRatioThreshold: must be a positive number"},
		{"negative fork read ratio threshold", "\nincremental:\n  forkReadRatioThreshold: -0.2", "qa/runtime.yaml: incremental.forkReadRatioThreshold: must be a positive number"},
		{"zero fork read window size", "\nincremental:\n  forkReadWindowSize: 0", "qa/runtime.yaml: incremental.forkReadWindowSize: must be a positive integer"},
		{"zero max changed files", "\nincremental:\n  maxChangedFiles: 0", "qa/runtime.yaml: incremental.maxChangedFiles: must be a positive integer"},
		{"zero auto rewarm cooldown", "\nincremental:\n  autoRewarmCooldownSeconds: 0", "qa/runtime.yaml: incremental.autoRewarmCooldownSeconds: must be a positive integer"},
		{"unknown incremental key", "\nincremental:\n  bogus: 1", "qa/runtime.yaml: incremental.bogus: unknown field"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := exampleRoot(t, map[string][2]string{
				"qa/runtime.yaml": {"maxConcurrentWarmups: 2", "maxConcurrentWarmups: 2" + c.block},
			})
			_, err := Load(root)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}
