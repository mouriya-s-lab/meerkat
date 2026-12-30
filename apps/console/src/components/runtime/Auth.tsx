import { Clipboard, openUrl, signal, Text, View } from "nsh";
import { AlertDialog, Dialog, Input } from "nsh/base";
import type { AccountView, AgyView, AuthRuntime, CatcherView, DoneOutcome, FlowOutcome, FlowView, OmpView, ProgramId, ProviderChoice, ProviderView, StoreView } from "meerkat-native";
import { lang } from "../../i18n";
import { auth, authFailure, catcherText } from "../../i18n/auth";
import { meerkat, refreshAuth } from "../../state/console";
import { Chip, Empty, Hairline, Heading, Panel, Small, TextButton } from "../ui";
import { Source } from "./Panels";

const AGY_PROVIDER = "google";
const POLL_MS = 2000;
const inputClass = "h-(--control) min-w-0 flex-1 rounded-(--radius-control) border border-input bg-background px-2 text-foreground";

type Sheet =
  | { kind: "choose"; omp: OmpView; programs: ProgramId[] }
  | { kind: "apiKey"; program: ProgramId; provider: ProviderChoice; programs: ProgramId[] }
  | { kind: "starting"; runtime: AuthRuntime; provider: string; programs: ProgramId[] }
  | { kind: "flow"; flow: FlowView; catcher: CatcherView; programs: ProgramId[] };

const sheet = signal<Sheet | null>(null);
const problem = signal<string | null>(null);
const entry = signal("");
const working = signal(false);
const results = signal<ReadonlyMap<string, string>>(new Map());
let generation = 0;
let opened = "";
let catching = "";

function note(key: string, text: string): void {
  results.update(previous => new Map(previous).set(key, text));
}

function isKind<T extends { kind: string }, K extends T["kind"]>(value: T, kind: K): value is Extract<T, { kind: K }> {
  return value.kind === kind;
}

function pick<T extends { kind: string }, K extends T["kind"]>(value: T, kind: K): Extract<T, { kind: K }> | null {
  return isKind(value, kind) ? value : null;
}

function authUrlOf(flow: FlowView): string | null {
  switch (flow.step.kind) {
    case "oauthLoopback": return flow.step.authUrl;
    case "manualCode": return flow.step.authUrl;
    case "deviceCode": return flow.step.verificationUri;
    case "starting": case "riskAck": return null;
  }
  return flow.step satisfies never;
}

async function openPage(url: string): Promise<void> {
  const result = await openUrl(url).catch(() => ({ opened: false }));
  problem.set(result.opened ? null : auth.openFailed());
}

function show(flow: FlowView, catcher: CatcherView, programs: ProgramId[], mine: number): void {
  if (mine !== generation) return;
  sheet.set({ kind: "flow", flow, catcher, programs });
  if (flow.state !== "pending") {
    void refreshAuth(programs);
    return;
  }
  const url = authUrlOf(flow);
  if (url && opened !== flow.id) {
    opened = flow.id;
    void openPage(url);
  }
  if (catcher.kind === "listening" && catching !== flow.id) {
    catching = flow.id;
    void catchCallback(flow, programs, mine);
  }
}

function applyOutcome(outcome: FlowOutcome, programs: ProgramId[], mine: number): boolean {
  if (mine !== generation) return false;
  if (outcome.kind === "failed") {
    problem.set(authFailure(outcome.failure));
    return false;
  }
  show(outcome.flow, outcome.catcher, programs, mine);
  return outcome.flow.state === "pending";
}

async function poll(flow: FlowView, programs: ProgramId[], mine: number): Promise<void> {
  while (mine === generation) {
    await new Promise<void>(resolve => setTimeout(resolve, POLL_MS));
    if (mine !== generation) return;
    const outcome = await meerkat.authFlow(flow.program, flow.id);
    if (outcome.kind === "failed" && outcome.failure.kind === "unknownFlow") {
      problem.set(authFailure(outcome.failure));
      return;
    }
    if (!applyOutcome(outcome, programs, mine) && outcome.kind === "flow") return;
  }
}

async function catchCallback(flow: FlowView, programs: ProgramId[], mine: number): Promise<void> {
  const caught = await meerkat.authCatch(flow.program, flow.id, lang());
  if (mine !== generation) return;
  switch (caught.kind) {
    case "forwarded": {
      const current = sheet();
      if (current?.kind === "flow") show(caught.flow, { kind: "manual" }, programs, mine);
      return;
    }
    case "rejected": {
      problem.set(authFailure(caught.failure));
      const current = sheet();
      if (current?.kind === "flow") sheet.set({ ...current, catcher: { kind: "manual" } });
      return;
    }
    case "stopped": case "timedOut": case "notListening": return;
  }
  return caught satisfies never;
}

function begin(): number {
  generation += 1;
  problem.set(null);
  entry.set("");
  return generation;
}

async function start(program: ProgramId, runtime: AuthRuntime, provider: string, programs: ProgramId[]): Promise<void> {
  const mine = begin();
  sheet.set({ kind: "starting", runtime, provider, programs });
  const outcome = await meerkat.authStart(program, runtime, provider);
  if (mine !== generation) return;
  if (outcome.kind === "failed") {
    problem.set(authFailure(outcome.failure));
    return;
  }
  if (applyOutcome(outcome, programs, mine)) void poll(outcome.flow, programs, mine);
}

async function resume(flow: FlowView, programs: ProgramId[]): Promise<void> {
  const mine = begin();
  sheet.set({ kind: "flow", flow, catcher: { kind: "manual" }, programs });
  opened = flow.id;
  const outcome = await meerkat.authFlow(flow.program, flow.id);
  if (applyOutcome(outcome, programs, mine) && outcome.kind === "flow") void poll(outcome.flow, programs, mine);
}

async function deliver(send: () => Promise<FlowOutcome>, programs: ProgramId[]): Promise<void> {
  const mine = generation;
  working.set(true);
  problem.set(null);
  const outcome = await send();
  working.set(false);
  if (applyOutcome(outcome, programs, mine)) entry.set("");
}

function close(): void {
  generation += 1;
  sheet.set(null);
  problem.set(null);
  entry.set("");
  working.set(false);
}

async function cancelFlow(flow: FlowView, programs: ProgramId[]): Promise<void> {
  const mine = begin();
  working.set(true);
  const outcome = await meerkat.authCancel(flow.program, flow.id);
  working.set(false);
  if (mine !== generation) return;
  if (outcome.kind === "failed" && outcome.failure.kind !== "unknownFlow") {
    problem.set(authFailure(outcome.failure));
    return;
  }
  await refreshAuth(programs);
  close();
}

async function saveKey(program: ProgramId, provider: ProviderChoice, programs: ProgramId[]): Promise<void> {
  const key = entry().trim();
  if (!key) return;
  working.set(true);
  problem.set(null);
  const outcome = await meerkat.authApiKey(program, provider.id, key);
  working.set(false);
  if (outcome.kind === "failed") {
    problem.set(authFailure(outcome.failure));
    return;
  }
  note(`omp:${program}:${provider.id}`, auth.saved());
  await refreshAuth(programs);
  close();
}

function logoutText(outcome: DoneOutcome): string {
  switch (outcome.kind) {
    case "done": return auth.loggedOut();
    case "failed": return outcome.failure.kind === "conflict" ? auth.logoutBlocked(outcome.failure.message) : authFailure(outcome.failure);
  }
  return outcome satisfies never;
}

async function confirmed(title: string, description: string): Promise<boolean> {
  const response = await AlertDialog.show({ title, description, closeOnEscape: true,
    actions: [{ id: "cancel", label: auth.cancel(), role: "cancel" }, { id: "logout", label: auth.logOut(), role: "destructive" }] });
  return response.action === "logout";
}

async function agyLogout(agy: AgyView, programs: ProgramId[]): Promise<void> {
  if (!await confirmed(auth.confirmAgyLogout(), auth.agyLogoutDetail(agy.email, programs))) return;
  const key = `agy:${agy.program}`;
  note(key, auth.loggingOut());
  const outcome = await meerkat.authAgyLogout(agy.program);
  note(key, logoutText(outcome));
  if (outcome.kind === "done") await refreshAuth(programs);
}

async function ompLogout(program: ProgramId, provider: ProviderView, account: AccountView, programs: ProgramId[]): Promise<void> {
  if (!await confirmed(auth.confirmOmpLogout(provider.name), auth.ompLogoutDetail(account.label || account.detail, programs))) return;
  const key = `account:${program}:${account.provider}:${account.credentialId}`;
  note(key, auth.loggingOut());
  const outcome = await meerkat.authOmpLogout(program, account.provider, account.credentialId);
  note(key, logoutText(outcome));
  if (outcome.kind === "done") await refreshAuth(programs);
}

function Result(props: { id: string }) {
  return <If when={results().get(props.id)}>{text => <Small class="w-full">{text()}</Small>}</If>;
}

function AgyRow(props: { agy: AgyView; programs: ProgramId[] }) {
  const a = () => props.agy;
  return <View class="flex-row flex-wrap items-center gap-2 px-3 py-2">
    <View class="min-w-[160px] flex-1 gap-1"><Text class="font-medium">{auth.agy()}</Text>
      <Text class="select-text text-(length:--text-small) text-ink-3">{a().email ?? auth.noEmail()}</Text></View>
    <Chip role={a().loggedIn ? "ok" : "warn"}>{a().loggedIn ? auth.signedIn() : auth.signedOut()}</Chip>
    <If when={a().loggedIn} else={<TextButton testID={`agy-signin-${a().program}`} primary label={auth.signIn()} onPress={() => void start(a().program, "agy", AGY_PROVIDER, props.programs)} />}>
      <TextButton testID={`agy-switch-${a().program}`} label={auth.switchAccount()} onPress={() => void start(a().program, "agy", AGY_PROVIDER, props.programs)} />
      <TextButton testID={`agy-logout-${a().program}`} label={auth.logOut()} onPress={() => void agyLogout(a(), props.programs)} />
    </If>
    <Result id={`agy:${a().program}`} />
  </View>;
}

function providerRole(p: ProviderView) {
  switch (p.auth) {
    case "authenticated": return "ok" as const;
    case "unauthenticated": return "warn" as const;
    case "unlisted": return "neutral" as const;
  }
  return p.auth satisfies never;
}

function providerState(p: ProviderView): string {
  switch (p.auth) {
    case "authenticated": return auth.authenticated();
    case "unauthenticated": return auth.unauthenticated();
    case "unlisted": return auth.unlisted();
  }
  return p.auth satisfies never;
}

function AccountRow(props: { program: ProgramId; provider: ProviderView; account: AccountView; programs: ProgramId[] }) {
  const a = () => props.account;
  const key = () => `account:${props.program}:${a().provider}:${a().credentialId}`;
  return <View class="flex-row flex-wrap items-center gap-2 py-1 pl-4">
    <View class="min-w-[140px] flex-1"><Text class="select-text">{a().label || a().detail}</Text><If when={a().label && a().detail}><Small>{a().detail}</Small></If></View>
    <Chip role="neutral">{auth.kind(a().kind)}</Chip>
    <If when={a().active}><Chip role="ok">{auth.active()}</Chip></If>
    <TextButton testID={`omp-logout-${a().provider}-${a().credentialId}`} label={auth.logOut()} onPress={() => void ompLogout(props.program, props.provider, a(), props.programs)} />
    <Result id={key()} />
  </View>;
}

function ProviderRow(props: { omp: OmpView; provider: ProviderView; programs: ProgramId[] }) {
  const p = () => props.provider;
  return <View class="gap-1 px-3 py-2"><View class="flex-row flex-wrap items-center gap-2">
    <Text class="min-w-[120px] flex-1 font-medium">{p().name}</Text>
    <Chip role={providerRole(p())}>{providerState(p())}</Chip>
    <TextButton testID={`omp-relogin-${p().id}`} label={auth.relogin()} onPress={() => void start(props.omp.program, "omp", p().id, props.programs)} />
  </View>
    <Each of={p().accounts} key={a => String(a.credentialId)}>{a => <AccountRow program={props.omp.program} provider={p()} account={a()} programs={props.programs} />}</Each>
    <Result id={`omp:${props.omp.program}:${p().id}`} />
  </View>;
}

function OmpSection(props: { omp: OmpView; programs: ProgramId[] }) {
  const o = () => props.omp;
  return <View><View class="flex-row flex-wrap items-center gap-2 px-3 pt-2">
    <Text class="flex-1 font-medium">{auth.omp()}</Text>
    <TextButton testID={`omp-connect-${o().program}`} label={auth.connect()} onPress={() => { begin(); sheet.set({ kind: "choose", omp: o(), programs: props.programs }); }} />
  </View>
    <If when={!o().signedIn.length}><View class="px-3 py-1"><Small>{auth.noProviders()}</Small></View></If>
    <Each of={o().signedIn} key={p => p.id}>{p => <ProviderRow omp={o()} provider={p()} programs={props.programs} />}</Each>
  </View>;
}

function brokenMessage(store: StoreView): string | null {
  switch (store.health.kind) {
    case "ready": return null;
    case "broken": return store.health.message;
  }
  return store.health satisfies never;
}

function StoreCard(props: { store: StoreView }) {
  const s = () => props.store;
  return <View testID={`auth-${s().key}`}>
    <View class="flex-row flex-wrap items-center gap-2 bg-secondary px-3 py-1">
      <Text class="font-semibold">{auth.shared(s().programs)}</Text>
      <If when={s().storeId}>{id => <Small class="font-mono">{id()}</Small>}</If>
    </View>
    <If when={brokenMessage(s())}>{message => <View class="gap-1 px-3 py-2">
      <View class="flex-row"><Chip role="fail">{auth.broken()}</Chip></View>
      <Text class="select-text text-fail-text">{message()}</Text><Small>{auth.brokenHint()}</Small>
    </View>}</If>
    <If when={s().agy}>{agy => <AgyRow agy={agy()} programs={s().programs} />}</If>
    <If when={s().omp}>{omp => <OmpSection omp={omp()} programs={s().programs} />}</If>
    <If when={s().flows.length}><View class="gap-1 px-3 py-2"><Small>{auth.pending()}</Small>
      <Each of={s().flows} key={f => `${f.program}:${f.id}`}>{f => <View class="flex-row flex-wrap items-center gap-2">
        <Text class="flex-1">{`${f().runtime} · ${f().provider}`}</Text><Small>{auth.on(f().program)}</Small>
        <TextButton testID={`auth-resume-${f().id}`} label={auth.resume()} onPress={() => void resume(f(), s().programs)} />
      </View>}</Each>
    </View></If>
    <Hairline />
  </View>;
}

function ChooseProvider(props: { omp: OmpView; programs: ProgramId[] }) {
  return <View class="gap-2"><Small>{auth.connectHint()}</Small>
    <Each of={props.omp.choices} key={c => c.id}>{c => <View class="flex-row flex-wrap items-center gap-2 border-b border-border py-1">
      <View class="min-w-[140px] flex-1"><Text>{c().name}</Text><Small class="font-mono">{c().id}</Small></View>
      <If when={c().authenticated}><Chip role="ok">{auth.authenticated()}</Chip></If>
      <If when={!c().available}><Chip role="neutral">{auth.unavailable()}</Chip></If>
      <TextButton testID={`connect-oauth-${c().id}`} disabled={!c().available} label={auth.signIn()} onPress={() => void start(props.omp.program, "omp", c().id, props.programs)} />
      <TextButton testID={`connect-apikey-${c().id}`} label={auth.apiKey()} onPress={() => { begin(); sheet.set({ kind: "apiKey", program: props.omp.program, provider: c(), programs: props.programs }); }} />
    </View>}</Each>
  </View>;
}

function ApiKeyForm(props: { program: ProgramId; provider: ProviderChoice; programs: ProgramId[] }) {
  return <View class="gap-2"><Text>{auth.apiKeyFor(props.provider.name)}</Text>
    <View class="flex-row gap-2"><Input testID="auth-apikey" masked autoCapitalize="none" autoCorrect={false} autoComplete="off" class={`${inputClass} font-mono`}
      accessibilityLabel={auth.apiKeyFor(props.provider.name)} placeholder={auth.apiKey()} value={entry()} onChange={e => entry.set(e.value)}
      onSubmit={() => void saveKey(props.program, props.provider, props.programs)} />
      <TextButton testID="auth-apikey-save" primary disabled={working() || !entry().trim()} label={auth.save()} onPress={() => void saveKey(props.program, props.provider, props.programs)} /></View>
  </View>;
}

function PasteBox(props: { flow: FlowView; programs: ProgramId[]; hint: string; label: string }) {
  const send = () => {
    const value = entry().trim();
    if (!value) return;
    const f = props.flow;
    void deliver(() => f.delivery === "callback" ? meerkat.authCallback(f.program, f.id, value) : meerkat.authInput(f.program, f.id, value), props.programs);
  };
  return <View class="gap-2"><Small>{props.hint}</Small>
    <View class="flex-row gap-2"><Input testID="auth-paste" autoCapitalize="none" autoCorrect={false} class={`${inputClass} font-mono`} accessibilityLabel={props.label}
      placeholder={props.label} value={entry()} onChange={e => entry.set(e.value)} onSubmit={send} />
      <TextButton testID="auth-paste-submit" primary disabled={working() || !entry().trim()} label={auth.submit()} onPress={send} /></View>
  </View>;
}

function OpenPage(props: { url: string }) {
  return <View class="flex-row flex-wrap gap-2">
    <TextButton testID="auth-open" primary label={auth.openPage()} onPress={() => void openPage(props.url)} />
    <TextButton testID="auth-copy-link" label={auth.copyLink()} onPress={() => void Clipboard.writeText(props.url)} />
  </View>;
}

function Catcher(props: { catcher: CatcherView }) {
  return <If when={catcherText(props.catcher)}>{text => <Text testID={`auth-catcher-${props.catcher.kind}`} class="text-(length:--text-small) text-ink-2">{text()}</Text>}</If>;
}

function FlowBody(props: { flow: FlowView; catcher: CatcherView; programs: ProgramId[] }) {
  const f = () => props.flow;
  const step = () => f().step;
  const manual = () => props.catcher.kind !== "listening";
  return <View class="gap-3">
    <View class="flex-row flex-wrap items-center gap-2"><Text class="font-medium">{`${f().runtime === "agy" ? auth.agy() : f().provider}`}</Text>
      <Chip role={f().state === "pending" ? "run" : f().state === "succeeded" ? "ok" : "fail"}>{auth.state(f().state)}</Chip><Small>{auth.on(f().program)}</Small></View>
    <If when={f().state === "pending"} else={<If when={f().error}>{error => <Text class="select-text text-fail-text">{error()}</Text>}</If>}>
      <If when={step().kind === "starting"}><Small>{auth.waiting()}</Small></If>
      <If when={pick(step(), "oauthLoopback")}>{s => <View class="gap-2">
        <OpenPage url={s().authUrl} /><Catcher catcher={props.catcher} />
        <If when={manual()}><PasteBox flow={f()} programs={props.programs} hint={auth.pasteHint()} label={auth.callbackUrl()} /></If>
      </View>}</If>
      <If when={pick(step(), "manualCode")}>{s => <View class="gap-2">
        <OpenPage url={s().authUrl} /><If when={s().prompt}><Text class="select-text">{s().prompt}</Text></If><Catcher catcher={props.catcher} />
        <If when={manual()}><PasteBox flow={f()} programs={props.programs} hint={auth.codeHint()} label={auth.code()} /></If>
      </View>}</If>
      <If when={pick(step(), "deviceCode")}>{s => <View class="gap-2">
        <Small>{auth.deviceHint()}</Small>
        <View class="flex-row flex-wrap items-center gap-2"><Text testID="auth-user-code" class="select-text font-mono text-(length:--text-heading) tracking-[0.2em] tabular-nums">{s().userCode}</Text>
          <TextButton testID="auth-copy-code" label={auth.copy()} onPress={() => void Clipboard.writeText(s().userCode)} /></View>
        <OpenPage url={s().verificationUri} />
      </View>}</If>
      <If when={pick(step(), "riskAck")}>{s => <View class="gap-2">
        <Text class="font-medium">{auth.riskTitle()}</Text><Text class="select-text">{s().prompt}</Text>
        <View class="flex-row"><TextButton testID="auth-ack" primary disabled={working()} label={auth.acknowledge()} onPress={() => void deliver(() => meerkat.authInput(f().program, f().id, "yes"), props.programs)} /></View>
      </View>}</If>
    </If>
  </View>;
}

function SheetBody(props: { sheet: Sheet }) {
  const s = () => props.sheet;
  const pending = () => {
    const f = pick(s(), "flow");
    return f && f.flow.state === "pending" ? f : null;
  };
  return <View class="gap-3">
    <If when={pick(s(), "choose")}>{c => <ChooseProvider omp={c().omp} programs={c().programs} />}</If>
    <If when={pick(s(), "apiKey")}>{k => <ApiKeyForm program={k().program} provider={k().provider} programs={k().programs} />}</If>
    <If when={s().kind === "starting"}><Small>{auth.starting()}</Small></If>
    <If when={pick(s(), "flow")}>{f => <FlowBody flow={f().flow} catcher={f().catcher} programs={f().programs} />}</If>
    <If when={problem()}>{text => <Text testID="auth-problem" class="select-text text-(length:--text-small) text-fail-text">{text()}</Text>}</If>
    <View class="flex-row flex-wrap justify-end gap-2">
      <If when={pending()} else={<TextButton testID="auth-close" primary={s().kind === "flow"} label={s().kind === "flow" ? auth.done() : auth.cancel()} onPress={close} />}>
        {f => <TextButton testID="auth-cancel" disabled={working()} label={auth.cancelFlow()} onPress={() => void cancelFlow(f().flow, f().programs)} />}
      </If>
    </View>
  </View>;
}

export function AuthPanel(props: { stores: StoreView[] }) {
  return <Panel title={auth.title()}>
    <Source id="councilAuth" /><Source id="qaAuth" /><Hairline />
    <If when={!props.stores.length}><Empty>{auth.none()}</Empty></If>
    <Each of={props.stores} key={s => s.key}>{s => <StoreCard store={s()} />}</Each>
    <Dialog open={!!sheet()} animation="none" onOpenChange={e => { if (!e.open) close(); }} accessibilityLabel={auth.connectTitle()}
      class="m-4 max-w-[520px] self-center rounded-(--radius-panel) border border-border bg-popover p-4">
      <If when={sheet()}>{s => <View testID="auth-sheet" class="gap-3"><Heading>{auth.connectTitle()}</Heading><SheetBody sheet={s()} /></View>}</If>
    </Dialog>
  </Panel>;
}
