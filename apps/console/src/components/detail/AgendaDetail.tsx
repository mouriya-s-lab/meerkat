import { computed, effect, horizontalSizeClass, Scroll, signal, Text, untracked, View } from "nsh";
import { Button, ResizablePanel, ResizablePanelGroup } from "nsh/base";
import { type AgendaDetailView, type AgendaStep, Detail } from "meerkat-native";
import { detail, reviewEvent } from "../../i18n/detail";
import { queueState, sessionState, shell } from "../../i18n/common";
import { issues } from "../../i18n/issues";
import { groupName } from "../../i18n/implementations";
import { short } from "../../i18n/time";
import { loadComments, meerkat, now, revision } from "../../state/console";
import { openDetail, openedAgenda, openImplementation } from "../../state/nav";
import { Hairline, Heading, Small, SourceBar, Title } from "../ui";
import { Action } from "../issues/List";
import { External } from "../implementations/Timeline";
import { Matrix } from "./Matrix";
import { SessionLog } from "../log/SessionLog";

function trackKey(s: AgendaStep) {
  return s.kind === "draft" ? `d${s.version}` : `r${s.from}:${s.to}`;
}

function Trail(props: { view: AgendaDetailView }) {
  const chosen = signal<string | null>(null);
  const h = () => props.view.history;
  const step = computed(() => h().steps.find((s) => trackKey(s) === chosen()) ?? h().steps.at(-1));
  const version = computed(() => {
    const s = step();
    return s && h().versions.find((v) => v.number === (s.kind === "draft" ? s.version : s.from));
  });
  const changes = computed(() => {
    const s = step();
    return s && h().versions.find((v) => v.number === (s.kind === "draft" ? s.version : s.to))?.changes;
  });
  return (
    <View class="gap-3 p-4">
      <Title>{props.view.title}</Title>
      <Small class="tabular-nums">
        {[
          props.view.agenda,
          props.view.key,
          props.view.state ? queueState(props.view.state) : props.view.projectStatus,
          props.view.created && short(props.view.created),
        ].filter(Boolean).join(" · ")}
      </Small>
      <If when={props.view.url}>{(url) => <External label={issues.github()} url={url()} />}</If>
      <SourceBar state={props.view.source} rows={3} onRetry={() => void loadComments(props.view.key)} />
      <If when={props.view.source.loaded}>
        <Hairline />
        <View class="flex-row flex-wrap gap-1">
          <Each of={h().steps}>
            {(s) => (
              <Action
                label={detail.step(s())}
                active={step() === s()}
                onPress={() => chosen.set(trackKey(s()))}
              />
            )}
          </Each>
        </View>
        <If when={version()} else={<Small>{detail.noDraft()}</Small>}>
          {(v) => (
            <View class="gap-2">
              <Small class="tabular-nums">
                {[short(v().started), v().ended && short(v().ended!)].filter(Boolean).join(" – ")}
              </Small>
              <Matrix version={v()} decision={h().decision} />
            </View>
          )}
        </If>
        <If when={changes()}>
          {(d) => (
            <View class="gap-2">
              <Hairline />
              <Heading>{detail.diff()}</Heading>
              <Small>{`v${d().from} → v${d().to}`}</Small>
              <Each of={d().rows}>
                {(r) => (
                  <View>
                    <Small>{r().same ? detail.unchanged(r().id) : r().id}</Small>
                    <Each of={r().lines}>
                      {(l) => (
                        <View>
                          <Small>{detail.field(l().field)}</Small>
                          <If when={l().before}>
                            {(a) => (
                              <View selectable>
                                <Text class="text-fail-text">{`− ${a()}`}</Text>
                              </View>
                            )}
                          </If>
                          <If when={l().after}>
                            {(b) => (
                              <View selectable>
                                <Text class="text-ok-text">{`+ ${b()}`}</Text>
                              </View>
                            )}
                          </If>
                        </View>
                      )}
                    </Each>
                  </View>
                )}
              </Each>
              <Small>{detail.revisionWhy(d())}</Small>
            </View>
          )}
        </If>
      </If>
      <If when={h().invalid.length}>
        <Heading>{detail.invalid()}</Heading>
        <Each of={h().invalid}>
          {(i) => (
            <View>
              <View selectable>
                <Text class="text-warn-text">{i().reason}</Text>
              </View>
              <External label={detail.comment()} url={i().url} />
            </View>
          )}
        </Each>
      </If>
      <If when={props.view.body}>
        <Hairline />
        <Heading>{detail.body()}</Heading>
        <View selectable>
          <Text>{props.view.body}</Text>
        </View>
      </If>
    </View>
  );
}

function Sidebar(props: { view: AgendaDetailView }) {
  const h = () => props.view.history;
  const open = signal<string | null>(null);
  return (
    <View class="gap-3 p-4">
      <Heading>{detail.decision()}</Heading>
      <If
        when={h().decision}
        else={
          <View class="gap-1">
            <Small>{detail.undecided()}</Small>
            <If when={h().stopped}>{(e) => <Text>{reviewEvent(e())}</Text>}</If>
            <If when={props.view.summary}>
              {(t) => (
                <View selectable>
                  <Text>{t()}</Text>
                </View>
              )}
            </If>
            <Each of={h().blockers}>
              {(s) => (
                <View selectable>
                  <Text class="text-fail-text">
                    {[detail.session(s()), s().error].filter(Boolean).join(" · ")}
                  </Text>
                </View>
              )}
            </Each>
          </View>
        }
      >
        {(d) => (
          <View class="gap-2">
            <Small>{`v${d().version}`}</Small>
            <Each of={d().rows}>
              {(r) => (
                <View>
                  <Text>{`${r().row} · ${detail.outcome(r().outcome)}`}</Text>
                  <Small class="tabular-nums">{`${r().approve} / ${r().threshold}`}</Small>
                  <View selectable>
                    <Text>{r().reason}</Text>
                  </View>
                </View>
              )}
            </Each>
            <External label={detail.comment()} url={d().post.url} />
          </View>
        )}
      </If>
      <If when={h().versions.some((v) => v.rulings.length)}>
        <Hairline />
        <Heading>{detail.rulings()}</Heading>
        <Each of={h().versions}>
          {(v) => (
            <View>
              <Each of={v().rulings}>
                {(r) => (
                  <View class="gap-1 py-1">
                    <Text>{`${r().row} · ${detail.ruled(r().category)}`}</Text>
                    <Small>{`${r().seat} · ${detail.round(v().round)}`}</Small>
                    <External label={detail.comment()} url={r().post.url} />
                  </View>
                )}
              </Each>
            </View>
          )}
        </Each>
      </If>
      <Hairline />
      <Heading>{detail.sessions()}</Heading>
      <If when={!h().rounds.some((r) => r.sessions.length)}>
        <Small>{detail.noSessions()}</Small>
      </If>
      <Each of={h().rounds} key={(r) => r.number}>
        {(r) => (
          <View class="gap-1">
            <Text class="font-semibold">{detail.round(r().number)}</Text>
            <Each of={r().events}>
              {(e) => {
                const event = e();
                return event.kind === "superseded"
                  ? <Action label={detail.event(event)} onPress={() => openDetail(event.by)} />
                  : <Small>{detail.event(event)}</Small>;
              }}
            </Each>
            <Each
              of={r().sessions}
              key={(s) => s.id}
            >
              {(s) => (
                <View>
                  <Button
                    testID={`round-session-${s().id}`}
                    accessibilityLabel={detail.session(s())}
                    accessibilityState={{ expanded: open() === s().id }}
                    class="min-h-(--row) justify-center rounded-(--radius-control) px-2 hover:bg-accent"
                    onPress={() => open.set(open() === s().id ? null : s().id)}
                  >
                    <Text>{detail.session(s())}</Text>
                    <Small class="tabular-nums">{`${sessionState(s().state)} · ${short(s().started)}`}</Small>
                  </Button>
                  <If when={s().error}>{(e) => <Text class="text-fail-text">{e()}</Text>}</If>
                  <If when={open() === s().id}>
                    <SessionLog session={s()} />
                  </If>
                </View>
              )}
            </Each>
          </View>
        )}
      </Each>
      <Hairline />
      <Heading>{detail.relates()}</Heading>
      <Each
        of={[{ label: issues.prerequisites(), keys: props.view.prerequisites }, {
          label: issues.blocks(),
          keys: props.view.blocking,
        }, { label: detail.supersedes(), keys: h().decision?.supersedes ?? [] }]}
      >
        {(g) => (
          <If when={g().keys.length}>
            <Small>{g().label}</Small>
            <Each of={g().keys}>{(k) => <Action label={k()} onPress={() => openDetail(k())} />}</Each>
          </If>
        )}
      </Each>
      <Heading>{detail.impl()}</Heading>
      <Each of={props.view.implementations}>
        {(i) => (
          <View>
            <Action label={i().title ?? i().key} onPress={() => openImplementation(i().key)} />
            <Small>{[i().key, i().group && groupName(i().group!)].filter(Boolean).join(" · ")}</Small>
          </View>
        )}
      </Each>
    </View>
  );
}

export function AgendaDetail(props: { issue: string }) {
  effect(() => {
    const key = props.issue;
    untracked(() => void loadComments(key));
  });
  const view = computed(() => {
    revision();
    return Detail.view(meerkat, props.issue, now());
  });
  return (
    <View testID="agenda-detail" class="flex-1 bg-background">
      <View class="min-h-(--toolbar) flex-row items-center gap-2 border-b border-border px-3">
        <Action label={shell.back()} onPress={() => openedAgenda.set(null)} />
      </View>
      <Each of={view() ? [view()!] : []} key={(v) => v.key}>
        {(v) => (
          <If
            when={horizontalSizeClass() === "compact"}
            else={
              <ResizablePanelGroup class="flex-1" handleClass="bg-border">
                <ResizablePanel minSize={280}>
                  <Scroll class="flex-1">
                    <Trail view={v()} />
                  </Scroll>
                </ResizablePanel>
                <ResizablePanel size={320} minSize={200}>
                  <Scroll class="flex-1">
                    <Sidebar view={v()} />
                  </Scroll>
                </ResizablePanel>
              </ResizablePanelGroup>
            }
          >
            <Scroll class="flex-1">
              <Trail view={v()} />
              <Sidebar view={v()} />
            </Scroll>
          </If>
        )}
      </Each>
    </View>
  );
}
