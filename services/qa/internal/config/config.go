package config

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
	"github.com/mouriya-s-lab/meerkat/packages/acprpc"
	"github.com/mouriya-s-lab/meerkat/packages/omprpc"
)

var MeerkatTools = []string{"meerkat_prewarm_ready", "meerkat_return_facts", "meerkat_reply", "meerkat_replace", "meerkat_escalate"}

var allowedQAFiles = []string{"runtime.yaml", "qa.yaml", "prewarms.yaml", "routing.yaml", "goals.yaml"}

type Config struct {
	Root       string
	Runtime    Runtime
	Agents     []Agent
	LaunchLink LaunchLink
	Prewarms   []Prewarm
	Routes     []Route
	Goals      Goals
	Repos      Repos
	Project    ProjectConfig
	Manifest   Manifest
}

type Manifest struct {
	LoadedAt time.Time `json:"loadedAt"`
	Files    []FileSHA `json:"files"`
}

type FileSHA struct {
	Path string `json:"path"`
	SHA  string `json:"sha"`
}

type Violation struct {
	File    string `json:"file"`
	Key     string `json:"key"`
	Message string `json:"message"`
}

func (v Violation) Error() string {
	if v.Key == "" {
		return v.File + ": " + v.Message
	}
	return v.File + ": " + v.Key + ": " + v.Message
}

type Runtime struct {
	Listen                 string       `yaml:"listen"`
	SessionsDir            string       `yaml:"sessionsDir"`
	CheckoutsDir           string       `yaml:"checkoutsDir"`
	OMP                    OMP          `yaml:"omp"`
	Agy                    *Agy         `yaml:"agy"`
	MaxContinuePrompts     int          `yaml:"maxContinuePrompts"`
	SessionTimeoutSeconds  int          `yaml:"sessionTimeoutSeconds"`
	MaxConcurrentWarmups   int          `yaml:"maxConcurrentWarmups"`
	MaxConcurrentLookups   int          `yaml:"maxConcurrentLookups"`
	MaxConcurrentQuestions int          `yaml:"maxConcurrentQuestions"`
	Incremental            *Incremental `yaml:"incremental,omitempty"`
}

type RewarmPolicy string

const (
	RewarmManual RewarmPolicy = "manual"
	RewarmAuto   RewarmPolicy = "auto"
)

type Incremental struct {
	RewarmPolicy              RewarmPolicy `yaml:"rewarmPolicy"`
	ForkReadRatioThreshold    float64      `yaml:"forkReadRatioThreshold"`
	ForkReadWindowSize        int          `yaml:"forkReadWindowSize"`
	MaxChangedFiles           int          `yaml:"maxChangedFiles"`
	AutoRewarmCooldownSeconds int          `yaml:"autoRewarmCooldownSeconds"`
}

const (
	defaultMaxConcurrentLookups      = 8
	defaultMaxConcurrentQuestions    = 4
	defaultRewarmPolicy              = RewarmManual
	defaultForkReadRatioThreshold    = 0.35
	defaultForkReadWindowSize        = 5
	defaultMaxChangedFiles           = 200
	defaultAutoRewarmCooldownSeconds = 300
)

func (r Runtime) IncrementalConfig() Incremental {
	out := Incremental{
		RewarmPolicy:              defaultRewarmPolicy,
		ForkReadRatioThreshold:    defaultForkReadRatioThreshold,
		ForkReadWindowSize:        defaultForkReadWindowSize,
		MaxChangedFiles:           defaultMaxChangedFiles,
		AutoRewarmCooldownSeconds: defaultAutoRewarmCooldownSeconds,
	}
	if r.Incremental == nil {
		return out
	}
	if r.Incremental.RewarmPolicy != "" {
		out.RewarmPolicy = r.Incremental.RewarmPolicy
	}
	if r.Incremental.ForkReadRatioThreshold > 0 {
		out.ForkReadRatioThreshold = r.Incremental.ForkReadRatioThreshold
	}
	if r.Incremental.ForkReadWindowSize > 0 {
		out.ForkReadWindowSize = r.Incremental.ForkReadWindowSize
	}
	if r.Incremental.MaxChangedFiles > 0 {
		out.MaxChangedFiles = r.Incremental.MaxChangedFiles
	}
	if r.Incremental.AutoRewarmCooldownSeconds > 0 {
		out.AutoRewarmCooldownSeconds = r.Incremental.AutoRewarmCooldownSeconds
	}
	return out
}

func (r Runtime) SessionTimeout() time.Duration {
	return time.Duration(r.SessionTimeoutSeconds) * time.Second
}

type OMP struct {
	Bin                 string   `yaml:"bin"`
	Profile             string   `yaml:"profile"`
	ProfileDir          string   `yaml:"-"`
	Extension           string   `yaml:"extension"`
	Extensions          []string `yaml:"extensions,omitempty"`
	ReadyTimeoutSeconds int      `yaml:"readyTimeoutSeconds"`
	ExitGraceSeconds    int      `yaml:"exitGraceSeconds"`
}

func (o OMP) ReadyTimeout() time.Duration { return time.Duration(o.ReadyTimeoutSeconds) * time.Second }

func (o OMP) ExitGrace() time.Duration { return time.Duration(o.ExitGraceSeconds) * time.Second }

type Agy struct {
	Bin                  string `yaml:"bin"`
	DataDir              string `yaml:"dataDir"`
	ReadyTimeoutSeconds  int    `yaml:"readyTimeoutSeconds"`
	ExitGraceSeconds     int    `yaml:"exitGraceSeconds"`
	AllowSummaryFallback bool   `yaml:"allowSummaryFallback"`
}

func (a Agy) ReadyTimeout() time.Duration { return time.Duration(a.ReadyTimeoutSeconds) * time.Second }

func (a Agy) ExitGrace() time.Duration { return time.Duration(a.ExitGraceSeconds) * time.Second }

var agyBuiltins = []string{"read", "grep", "glob"}

type Agent struct {
	ID          string   `yaml:"id"`
	Description string   `yaml:"description"`
	Prompt      string   `yaml:"prompt"`
	Tools       []string `yaml:"tools"`
}

func (a Agent) ToolsArg() string {
	return strings.Join(append(append([]string(nil), a.Tools...), MeerkatTools...), ",")
}

type LaunchLink struct {
	Base     string   `yaml:"base" json:"base"`
	Frontend Frontend `yaml:"frontend" json:"frontend"`
}

type Frontend struct {
	Kind string `yaml:"kind" json:"kind"`
}

type Prewarm struct {
	ID     string
	Agent  string
	Repo   string
	Branch string
	Model  string
	Focus  string
}

func PrewarmID(agent, repo, model string) string {
	return agent + "." + strings.ReplaceAll(repo, "/", "__") + "." +
		strings.NewReplacer("/", "__", ":", "_").Replace(model)
}

type Route struct {
	Repo  string
	Agent string
	Tiers Tiers
}

type routeEntry struct {
	Repo   string   `yaml:"repo"`
	Agent  string   `yaml:"agent"`
	Agents []string `yaml:"agents"`
	Tiers  Tiers    `yaml:"tiers"`
}

type Tiers struct {
	Simple  string `yaml:"simple"`
	Complex string `yaml:"complex"`
}

type Tier string

const (
	TierSimple  Tier = "simple"
	TierComplex Tier = "complex"
)

func ParseTier(s string) (Tier, bool) {
	switch t := Tier(s); t {
	case TierSimple, TierComplex:
		return t, true
	}
	return "", false
}

func (t Tiers) Model(tier Tier) string {
	switch tier {
	case TierSimple:
		return t.Simple
	case TierComplex:
		return t.Complex
	}
	panic(fmt.Sprintf("unhandled tier %q", tier))
}

type Goals struct {
	Prewarm  Goal `yaml:"prewarm"`
	Lookup   Goal `yaml:"lookup"`
	Question Goal `yaml:"question"`
}

type Goal struct {
	CompletionTools []string `yaml:"completionTools"`
	Opening         string   `yaml:"opening"`
	Continue        string   `yaml:"continue"`

	opening, cont *template.Template
}

type PrewarmVars struct{ Repo, Branch, Focus string }

type LookupVars struct{ Seat, Agenda, Repo, Question string }

type QuestionVars struct {
	Issue, IssueTitle, IssueBody, Question string
	Tier                                   Tier
}

func (g Goal) Render(vars any) (opening, cont string, err error) {
	var o, c strings.Builder
	if err := g.opening.Execute(&o, vars); err != nil {
		return "", "", err
	}
	if err := g.cont.Execute(&c, vars); err != nil {
		return "", "", err
	}
	return o.String(), c.String(), nil
}

type Repos struct {
	Agenda AgendaRepo `yaml:"agenda"`
	Code   []CodeRepo `yaml:"code"`
	Design []string   `yaml:"design"`
	OMP    []string   `yaml:"omp"`
}

type AgendaRepo struct {
	Repo    string  `yaml:"repo"`
	Project Project `yaml:"project"`
}

type Project struct {
	Owner  string `yaml:"owner" json:"owner"`
	Number int    `yaml:"number" json:"number"`
}

type CodeRepo struct {
	Repo string `yaml:"repo" json:"repo"`
	Cwd  string `yaml:"cwd" json:"cwd"`
}

func (r Repos) CodeRepo(repo string) (CodeRepo, bool) {
	for _, c := range r.Code {
		if sameRepo(c.Repo, repo) {
			return c, true
		}
	}
	return CodeRepo{}, false
}

func sameRepo(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func (r Repos) Canonical(repo string) (string, bool) {
	if c, ok := r.CodeRepo(repo); ok {
		return c.Repo, true
	}
	for _, list := range [][]string{r.Design, r.OMP} {
		for _, name := range list {
			if sameRepo(name, repo) {
				return name, true
			}
		}
	}
	return "", false
}

type ProjectConfig struct {
	Fields ProjectFields `yaml:"fields" json:"fields"`
}

type ProjectFields struct {
	Status   SelectField[StatusOptions]   `yaml:"status" json:"status"`
	Kind     SelectField[KindOptions]     `yaml:"kind" json:"kind"`
	Agenda   NamedField                   `yaml:"agenda" json:"agenda"`
	Proposer SelectField[ProposerOptions] `yaml:"proposer" json:"proposer"`
}

type SelectField[O any] struct {
	Name    string `yaml:"name" json:"name"`
	Options O      `yaml:"options" json:"options"`
}

type NamedField struct {
	Name string `yaml:"name" json:"name"`
}

type StatusOptions struct {
	Todo       string `yaml:"todo" json:"todo"`
	InProgress string `yaml:"inProgress" json:"inProgress"`
	Done       string `yaml:"done" json:"done"`
	Superseded string `yaml:"superseded" json:"superseded"`
}

type KindOptions struct {
	User           string `yaml:"user" json:"user"`
	Proposal       string `yaml:"proposal" json:"proposal"`
	Implementation string `yaml:"implementation" json:"implementation"`
}

type ProposerOptions struct {
	User         string `yaml:"user" json:"user"`
	QA           string `yaml:"qa" json:"qa"`
	Coordination string `yaml:"coordination" json:"coordination"`
}

func (r Repos) Readable(repo string) bool {
	_, ok := r.Canonical(repo)
	return ok
}

func (c *Config) Agent(id string) (Agent, bool) {
	for _, a := range c.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

func (c *Config) Prewarm(id string) (Prewarm, bool) {
	for _, p := range c.Prewarms {
		if p.ID == id {
			return p, true
		}
	}
	return Prewarm{}, false
}

func (c *Config) RoutesFor(repo string) []Route {
	var out []Route
	for _, r := range c.Routes {
		if sameRepo(r.Repo, repo) {
			out = append(out, r)
		}
	}
	return out
}

func (c *Config) RouteOf(repo, agent string) (Route, bool) {
	for _, r := range c.Routes {
		if sameRepo(r.Repo, repo) && r.Agent == agent {
			return r, true
		}
	}
	return Route{}, false
}

func (c *Config) ResolveRoute(repo, agent string, model func(Route) string) (Route, bool) {
	if agent != "" {
		return c.RouteOf(repo, agent)
	}
	routes := c.RoutesFor(repo)
	for _, r := range routes {
		if _, ok := c.Prewarm(PrewarmID(r.Agent, r.Repo, model(r))); ok {
			return r, true
		}
	}
	if len(routes) == 0 {
		return Route{}, false
	}
	return routes[0], true
}

type qaFile struct {
	Agents     []Agent    `yaml:"agents"`
	LaunchLink LaunchLink `yaml:"launchLink"`
}

type prewarmsFile struct {
	Prewarms []prewarmEntry `yaml:"prewarms"`
}

type prewarmEntry struct {
	Agent  string   `yaml:"agent"`
	Repo   string   `yaml:"repo"`
	Branch string   `yaml:"branch"`
	Models []string `yaml:"models"`
	Focus  string   `yaml:"focus"`
}

type routingFile struct {
	Routes []routeEntry `yaml:"routes"`
}

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9-]+$`)
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

func Load(root string) (*Config, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	cfg, vs := load(os.DirFS(abs), abs, true)
	if len(vs) > 0 {
		return nil, joinViolations(vs)
	}
	return cfg, nil
}

func joinViolations(vs []Violation) error {
	errs := make([]error, len(vs))
	for i, v := range vs {
		errs[i] = v
	}
	return errors.Join(errs...)
}

func load(fsys fs.FS, root string, probeHost bool) (*Config, []Violation) {
	loadedAt := time.Now().UTC()
	qaDir := filepath.Join(root, "qa")
	var (
		rt  Runtime
		qf  qaFile
		pf  prewarmsFile
		rf  routingFile
		gl  Goals
		rep Repos
		prj ProjectConfig
	)
	v := &validator{fsys: fsys, root: root, probeHost: probeHost, files: map[string]*ast.File{}, shas: map[string]string{}}
	v.checkUnknownQAFiles()
	for _, f := range []struct {
		rel string
		dst any
	}{
		{"qa/runtime.yaml", &rt},
		{"qa/qa.yaml", &qf},
		{"qa/prewarms.yaml", &pf},
		{"qa/routing.yaml", &rf},
		{"qa/goals.yaml", &gl},
		{"shared/repos.yaml", &rep},
		{"shared/project.yaml", &prj},
	} {
		file := v.decode(f.rel, f.dst)
		if file == nil {
			return nil, v.errs
		}
		v.files[f.rel] = file
	}

	cfg := &Config{Root: root, Runtime: rt, Agents: qf.Agents, LaunchLink: qf.LaunchLink, Goals: gl, Repos: rep, Project: prj}
	resolve := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(qaDir, p)
	}

	{
		f := v.file("qa/runtime.yaml")
		r := &cfg.Runtime
		f.str("listen", r.Listen)
		f.str("sessionsDir", r.SessionsDir)
		f.str("checkoutsDir", r.CheckoutsDir)
		f.str("omp.bin", r.OMP.Bin)
		if f.str("omp.profile", r.OMP.Profile) {
			dir, err := omprpc.ProfileDir(r.OMP.Profile)
			if err != nil {
				f.errorf("omp.profile", "%v", err)
			}
			r.OMP.ProfileDir = dir
		}
		f.str("omp.extension", r.OMP.Extension)
		f.positive("omp.readyTimeoutSeconds", r.OMP.ReadyTimeoutSeconds)
		f.positive("omp.exitGraceSeconds", r.OMP.ExitGraceSeconds)
		f.positive("maxContinuePrompts", r.MaxContinuePrompts)
		f.positive("sessionTimeoutSeconds", r.SessionTimeoutSeconds)
		f.positive("maxConcurrentWarmups", r.MaxConcurrentWarmups)
		f.optionalPositive("maxConcurrentLookups", &r.MaxConcurrentLookups, defaultMaxConcurrentLookups)
		f.optionalPositive("maxConcurrentQuestions", &r.MaxConcurrentQuestions, defaultMaxConcurrentQuestions)
		r.SessionsDir = resolve(r.SessionsDir)
		r.CheckoutsDir = resolve(r.CheckoutsDir)
		r.OMP.Extension = resolve(r.OMP.Extension)
		if r.OMP.Extension != "" {
			f.reference("omp.extension", r.OMP.Extension)
		}
		for i, ext := range r.OMP.Extensions {
			key := fmt.Sprintf("omp.extensions[%d]", i)
			if !f.str(key, ext) {
				continue
			}
			r.OMP.Extensions[i] = resolve(strings.TrimSpace(ext))
			f.reference(key, r.OMP.Extensions[i])
		}
		if a := r.Agy; a != nil {
			f.str("agy.bin", a.Bin)
			f.str("agy.dataDir", a.DataDir)
			f.positive("agy.readyTimeoutSeconds", a.ReadyTimeoutSeconds)
			f.positive("agy.exitGraceSeconds", a.ExitGraceSeconds)
			a.DataDir = resolve(a.DataDir)
		}
		if inc := r.Incremental; inc != nil {
			if f.has("incremental.rewarmPolicy") {
				switch inc.RewarmPolicy {
				case RewarmManual, RewarmAuto:
				default:
					f.errorf("incremental.rewarmPolicy", "must be manual or auto, got %q", inc.RewarmPolicy)
				}
			} else {
				inc.RewarmPolicy = defaultRewarmPolicy
			}
			if f.has("incremental.forkReadRatioThreshold") {
				if !(inc.ForkReadRatioThreshold > 0) || math.IsInf(inc.ForkReadRatioThreshold, 0) {
					f.errorf("incremental.forkReadRatioThreshold", "must be a positive number, got %v", inc.ForkReadRatioThreshold)
				}
			} else {
				inc.ForkReadRatioThreshold = defaultForkReadRatioThreshold
			}
			f.optionalPositive("incremental.forkReadWindowSize", &inc.ForkReadWindowSize, defaultForkReadWindowSize)
			f.optionalPositive("incremental.maxChangedFiles", &inc.MaxChangedFiles, defaultMaxChangedFiles)
			f.optionalPositive("incremental.autoRewarmCooldownSeconds", &inc.AutoRewarmCooldownSeconds, defaultAutoRewarmCooldownSeconds)
		}
	}

	{
		f := v.file("shared/repos.yaml")
		f.repo("agenda.repo", rep.Agenda.Repo)
		f.str("agenda.project.owner", rep.Agenda.Project.Owner)
		f.positive("agenda.project.number", rep.Agenda.Project.Number)
		f.present("code", rep.Code != nil)
		for i, c := range rep.Code {
			f.repo(fmt.Sprintf("code[%d].repo", i), c.Repo)
			f.str(fmt.Sprintf("code[%d].cwd", i), c.Cwd)
		}
		f.present("design", rep.Design != nil)
		for i, name := range rep.Design {
			f.repo(fmt.Sprintf("design[%d]", i), name)
		}
		f.present("omp", rep.OMP != nil)
		for i, name := range rep.OMP {
			f.repo(fmt.Sprintf("omp[%d]", i), name)
		}
	}

	{
		f := v.file("shared/project.yaml")
		pf := prj.Fields
		for _, s := range []struct{ path, value string }{
			{"fields.status.name", pf.Status.Name},
			{"fields.status.options.todo", pf.Status.Options.Todo},
			{"fields.status.options.inProgress", pf.Status.Options.InProgress},
			{"fields.status.options.done", pf.Status.Options.Done},
			{"fields.status.options.superseded", pf.Status.Options.Superseded},
			{"fields.kind.name", pf.Kind.Name},
			{"fields.kind.options.user", pf.Kind.Options.User},
			{"fields.kind.options.proposal", pf.Kind.Options.Proposal},
			{"fields.kind.options.implementation", pf.Kind.Options.Implementation},
			{"fields.agenda.name", pf.Agenda.Name},
			{"fields.proposer.name", pf.Proposer.Name},
			{"fields.proposer.options.user", pf.Proposer.Options.User},
			{"fields.proposer.options.qa", pf.Proposer.Options.QA},
			{"fields.proposer.options.coordination", pf.Proposer.Options.Coordination},
		} {
			f.str(s.path, s.value)
		}
	}

	agentIDs := map[string]bool{}
	{
		f := v.file("qa/qa.yaml")
		f.nonEmpty("agents", len(cfg.Agents))
		for i := range cfg.Agents {
			a := &cfg.Agents[i]
			p := fmt.Sprintf("agents[%d]", i)
			switch {
			case a.ID == "":
				f.missing(p + ".id")
			case !idPattern.MatchString(a.ID):
				f.errorf(p+".id", "%q does not match [a-z0-9-]+", a.ID)
			case agentIDs[a.ID]:
				f.errorf(p+".id", "duplicate agent %q", a.ID)
			}
			agentIDs[a.ID] = true
			f.str(p+".description", a.Description)
			if f.str(p+".prompt", a.Prompt) {
				prompt := a.Prompt
				a.Prompt = resolve(a.Prompt)
				if _, inside := rootRel(root, a.Prompt); inside {
					f.reference(p+".prompt", a.Prompt)
				} else {
					f.errorf(p+".prompt", "%q is outside the configuration root", prompt)
				}
			}
			f.nonEmpty(p+".tools", len(a.Tools))
			for j, t := range a.Tools {
				f.str(fmt.Sprintf("%s.tools[%d]", p, j), t)
			}
		}
		if f.has("launchLink") {
			f.url("launchLink.base", cfg.LaunchLink.Base)
			f.str("launchLink.frontend.kind", cfg.LaunchLink.Frontend.Kind)
		} else {
			f.missing("launchLink")
		}
	}

	prewarmKeys := map[string]bool{}
	agyMissing := false
	{
		f := v.file("qa/prewarms.yaml")
		f.nonEmpty("prewarms", len(pf.Prewarms))
		for i, e := range pf.Prewarms {
			p := fmt.Sprintf("prewarms[%d]", i)
			if f.str(p+".agent", e.Agent) && !agentIDs[e.Agent] {
				f.errorf(p+".agent", "unknown agent %q", e.Agent)
			}
			if f.repo(p+".repo", e.Repo) && !rep.Readable(e.Repo) {
				f.errorf(p+".repo", "%s is not listed in shared/repos.yaml code, design or omp", e.Repo)
			}
			if canonical, ok := rep.Canonical(e.Repo); ok {
				e.Repo = canonical
			}
			f.str(p+".branch", e.Branch)
			f.nonEmpty(p+".models", len(e.Models))
			for j, m := range e.Models {
				mp := fmt.Sprintf("%s.models[%d]", p, j)
				if !f.str(mp, m) {
					continue
				}
				key := e.Agent + "|" + e.Repo + "|" + m
				if prewarmKeys[key] {
					f.errorf(mp, "duplicate prewarm for agent %s, repo %s, model %s", e.Agent, e.Repo, m)
					continue
				}
				if acprpc.IsAgyModel(m) {
					if _, _, err := acprpc.ParseModel(m); err != nil {
						f.errorf(mp, "%v", err)
					}
					if a, ok := cfg.Agent(e.Agent); ok {
						bad := slices.DeleteFunc(slices.Clone(a.Tools), func(t string) bool { return slices.Contains(agyBuiltins, t) })
						if len(bad) > 0 {
							f.errorf(mp, "agent %s lists %s; an agy prewarm may use only the read-only built-ins read, grep, glob", e.Agent, strings.Join(bad, ", "))
						}
					}
					if cfg.Runtime.Agy == nil && !agyMissing {
						agyMissing = true
						v.file("qa/runtime.yaml").errorf("agy", "missing; prewarm %s runs %s", PrewarmID(e.Agent, e.Repo, m), m)
					}
				}
				prewarmKeys[key] = true
				cfg.Prewarms = append(cfg.Prewarms, Prewarm{
					ID: PrewarmID(e.Agent, e.Repo, m), Agent: e.Agent, Repo: e.Repo,
					Branch: e.Branch, Model: m, Focus: e.Focus,
				})
			}
		}
	}

	{
		f := v.file("qa/routing.yaml")
		f.nonEmpty("routes", len(rf.Routes))
		routed := map[string]bool{}
		for i, e := range rf.Routes {
			p := fmt.Sprintf("routes[%d]", i)
			repo := e.Repo
			if canonical, ok := rep.Canonical(repo); ok {
				repo = canonical
			}
			repoOK := f.repo(p+".repo", repo)
			tierOK := map[string]bool{}
			for _, t := range []struct{ key, model string }{{"simple", e.Tiers.Simple}, {"complex", e.Tiers.Complex}} {
				tierOK[t.key] = f.str(p+".tiers."+t.key, t.model)
			}
			for _, a := range f.routeAgents(p, e) {
				if !f.str(a.key, a.id) {
					continue
				}
				if !agentIDs[a.id] {
					f.errorf(a.key, "unknown agent %q", a.id)
					continue
				}
				if repoOK {
					pair := repo + "|" + a.id
					if routed[pair] {
						f.errorf(a.key, "repo %s is routed to agent %s more than once", repo, a.id)
						continue
					}
					routed[pair] = true
				}
				for _, t := range []struct{ key, model string }{{"simple", e.Tiers.Simple}, {"complex", e.Tiers.Complex}} {
					if tierOK[t.key] && !prewarmKeys[a.id+"|"+repo+"|"+t.model] {
						f.errorf(p+".tiers."+t.key, "no prewarm in qa/prewarms.yaml for agent %s, repo %s, model %s", a.id, repo, t.model)
					}
				}
				cfg.Routes = append(cfg.Routes, Route{Repo: repo, Agent: a.id, Tiers: e.Tiers})
			}
		}
	}

	{
		f := v.file("qa/goals.yaml")
		f.goal("prewarm", &cfg.Goals.Prewarm, PrewarmVars{})
		f.goal("lookup", &cfg.Goals.Lookup, LookupVars{})
		f.goal("question", &cfg.Goals.Question, QuestionVars{})
	}

	if len(v.errs) > 0 {
		return nil, v.errs
	}
	cfg.Manifest = v.manifest(loadedAt)
	return cfg, nil
}

type validator struct {
	fsys      fs.FS
	root      string
	probeHost bool
	errs      []Violation
	files     map[string]*ast.File
	shas      map[string]string
}

func (v *validator) checkUnknownQAFiles() {
	entries, err := fs.ReadDir(v.fsys, "qa")
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if (strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")) && !slices.Contains(allowedQAFiles, name) {
			v.errs = append(v.errs, Violation{File: "qa/" + name, Message: "unknown configuration file"})
		}
	}
}

type fileValidator struct {
	v    *validator
	name string
}

func (v *validator) file(name string) fileValidator { return fileValidator{v, name} }

func (f fileValidator) has(path string) bool {
	p, err := yaml.PathString("$." + path)
	if err != nil {
		panic(fmt.Sprintf("config: bad key path %q: %v", path, err))
	}
	node, err := p.FilterFile(f.v.files[f.name])
	return err == nil && node != nil
}

func (f fileValidator) errorf(path, format string, args ...any) {
	f.v.errs = append(f.v.errs, Violation{File: f.name, Key: path, Message: fmt.Sprintf(format, args...)})
}

func (f fileValidator) missing(path string) { f.errorf(path, "missing") }

func (f fileValidator) str(path, s string) bool {
	if strings.TrimSpace(s) == "" {
		f.missing(path)
		return false
	}
	return true
}

func (f fileValidator) present(path string, ok bool) {
	if !ok {
		f.missing(path)
	}
}

func (f fileValidator) nonEmpty(path string, n int) {
	if n == 0 {
		f.missing(path)
	}
}

func (f fileValidator) positive(path string, n int) {
	switch {
	case n > 0:
	case f.has(path):
		f.errorf(path, "must be a positive integer, got %d", n)
	default:
		f.missing(path)
	}
}

func (f fileValidator) optionalPositive(path string, n *int, def int) {
	switch {
	case !f.has(path):
		*n = def
	case *n < 1:
		f.errorf(path, "must be a positive integer, got %d", *n)
	}
}

type routeAgent struct{ key, id string }

func (f fileValidator) routeAgents(p string, e routeEntry) []routeAgent {
	one, many := f.has(p+".agent"), f.has(p+".agents")
	switch {
	case one && many:
		f.errorf(p+".agents", "set either agent or agents, not both")
	case many:
		f.nonEmpty(p+".agents", len(e.Agents))
		out := make([]routeAgent, len(e.Agents))
		for j, id := range e.Agents {
			out[j] = routeAgent{fmt.Sprintf("%s.agents[%d]", p, j), id}
		}
		return out
	case one:
		return []routeAgent{{p + ".agent", e.Agent}}
	default:
		f.errorf(p+".agent", "missing: set agent or agents")
	}
	return nil
}

func (f fileValidator) repo(path, s string) bool {
	if !f.str(path, s) {
		return false
	}
	if !repoPattern.MatchString(s) {
		f.errorf(path, "%q is not owner/name", s)
		return false
	}
	return true
}

func (f fileValidator) url(path, s string) {
	if f.str(path, s) && !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		f.errorf(path, "%q is not an http(s) URL", s)
	}
}

func (f fileValidator) reference(path, abs string) {
	if rel, ok := rootRel(f.v.root, abs); ok {
		if _, err := f.v.read(rel); err != nil {
			f.errorf(path, "%s", fsMessage(err))
		}
		return
	}
	if !f.v.probeHost {
		return
	}
	if _, err := os.Stat(abs); err != nil {
		f.errorf(path, "%s", fsMessage(err))
	}
}

func rootRel(root, abs string) (string, bool) {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	return rel, fs.ValidPath(rel)
}

func (f fileValidator) goal(path string, g *Goal, sample any) {
	f.nonEmpty(path+".completionTools", len(g.CompletionTools))
	for i, t := range g.CompletionTools {
		if f.str(fmt.Sprintf("%s.completionTools[%d]", path, i), t) && !slices.Contains(MeerkatTools, t) {
			f.errorf(fmt.Sprintf("%s.completionTools[%d]", path, i), "%q is not a plugin tool (%s)", t, strings.Join(MeerkatTools, ", "))
		}
	}
	for _, t := range []struct {
		key string
		src string
		dst **template.Template
	}{{"opening", g.Opening, &g.opening}, {"continue", g.Continue, &g.cont}} {
		tp := path + "." + t.key
		if !f.str(tp, t.src) {
			continue
		}
		tmpl, err := template.New(tp).Option("missingkey=error").Parse(t.src)
		if err == nil {
			err = tmpl.Execute(&strings.Builder{}, sample)
		}
		if err != nil {
			f.errorf(tp, "%v", err)
			continue
		}
		*t.dst = tmpl
	}
}

func (v *validator) decode(rel string, dst any) *ast.File {
	b, err := v.read(rel)
	if err != nil {
		v.errs = append(v.errs, Violation{File: rel, Message: fsMessage(err)})
		return nil
	}
	err = yaml.UnmarshalWithOptions(b, dst, yaml.DisallowUnknownField(), yaml.Strict())
	if err == nil {
		file, err := parser.ParseBytes(b, 0)
		if err != nil {
			v.errs = append(v.errs, Violation{File: rel, Message: err.Error()})
			return nil
		}
		return file
	}
	var ye interface {
		GetMessage() string
		GetToken() *token.Token
	}
	if errors.As(err, &ye) && ye.GetToken() != nil {
		if path := keyPath(b, ye.GetToken().Position); path != "" {
			v.errs = append(v.errs, Violation{File: rel, Key: path, Message: ye.GetMessage()})
		} else {
			v.errs = append(v.errs, Violation{File: rel, Message: fmt.Sprintf("line %d: %s", ye.GetToken().Position.Line, ye.GetMessage())})
		}
		return nil
	}
	v.errs = append(v.errs, Violation{File: rel, Message: err.Error()})
	return nil
}

func (v *validator) read(rel string) ([]byte, error) {
	b, err := fs.ReadFile(v.fsys, rel)
	if err != nil {
		return nil, err
	}
	v.shas[rel] = blobSHA(b)
	return b, nil
}

func (v *validator) manifest(loadedAt time.Time) Manifest {
	files := make([]FileSHA, 0, len(v.shas))
	for p, sha := range v.shas {
		files = append(files, FileSHA{Path: p, SHA: sha})
	}
	slices.SortFunc(files, func(a, b FileSHA) int { return strings.Compare(a.Path, b.Path) })
	return Manifest{LoadedAt: loadedAt, Files: files}
}

func blobSHA(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func fsMessage(err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ErrNotExist.Error()
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func keyPath(src []byte, pos *token.Position) string {
	file, err := parser.ParseBytes(src, 0)
	if err != nil || pos == nil {
		return ""
	}
	var found string
	for _, doc := range file.Docs {
		ast.Walk(visitFunc(func(n ast.Node) bool {
			if found != "" {
				return false
			}
			if tk := n.GetToken(); tk != nil && tk.Position.Line == pos.Line && tk.Position.Column == pos.Column {
				found = n.GetPath()
				return false
			}
			return true
		}), doc)
	}
	found = strings.TrimPrefix(strings.TrimPrefix(found, "$"), ".")
	return found
}

type visitFunc func(ast.Node) bool

func (f visitFunc) Visit(n ast.Node) ast.Visitor {
	if f(n) {
		return f
	}
	return nil
}
