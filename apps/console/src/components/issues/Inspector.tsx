import { openUrl, Scroll, Text, View } from "nsh";
import type { IssueInspector, IssuesView } from "meerkat-native";
import { noticeText, queue } from "../../i18n/auth";
import { issues, stateName } from "../../i18n/issues";
import { now, retryNotices, retryReview } from "../../state/console";
import { shell } from "../../i18n/common";
import { names } from "../../i18n";
import { openDetail, selectedIssue } from "../../state/nav";
import { Heading, Small } from "../ui";
import { Action } from "./List";

function Relations(props: { title: string; ids: number[]; view: IssuesView }) {
  return (
    <View class="gap-1">
      <Heading>{props.title}</Heading>
      <If when={!props.ids.length}>
        <Small>{issues.none()}</Small>
      </If>
      <Each of={props.ids}>
        {(i) => (
          <Action
            label={`${props.view.nodes[i()].agenda} · ${props.view.nodes[i()].title}`}
            onPress={() => selectedIssue.set(props.view.nodes[i()].key)}
          />
        )}
      </Each>
    </View>
  );
}
export function Inspector(props: { view: IssuesView; info: IssueInspector }) {
  const n = () => props.view.nodes[props.info.node];
  const waiting = () => {
    const status = n().status;
    return status.kind === "queue" && (status.state === "held" || status.state === "blocked");
  };
  const failed = () => {
    const status = n().status;
    return status.kind === "queue" && status.state === "failed";
  };
  const notice = () => retryNotices().get(n().key);
  return (
    <Scroll class="flex-1 border-l border-border">
      <View class="gap-4 p-4" testID={`inspector-${n().key}`}>
        <View class="gap-1">
          <Small>{`${n().agenda} · ${stateName(n().status, props.view.statusField)}`}</Small>
          <Heading>{n().title}</Heading>
          <Small>
            {[
              issues.kind(n().user),
              n().proposer && issues.proposer(n().proposer!),
              n().updatedMs === null ? null : shell.updated(n().updatedMs!, now()),
            ].filter(Boolean).join(" · ")}
          </Small>
          <Text class="select-text text-ink-3">{n().key}</Text>
        </View>
        <View class="flex-row flex-wrap gap-2">
          <Action label={issues.detail()} active onPress={() => openDetail(n().key)} />
          <Action label={issues.github()} onPress={() => void openUrl(n().url)} />
          <If when={failed()}>
            <Action id={`retry-review-${n().key}`} label={queue.retry()} onPress={() => void retryReview(n().key)} />
          </If>
        </View>
        <If when={notice()}>
          {(r) => <Small>{noticeText(r(), "retry")}</Small>}
        </If>
        <If when={n().review}>
          {(r) => (
            <View class="gap-1">
              <Heading>{issues.summary(r())}</Heading>
              <Small>{`${issues.voted()} · ${names(r().votes)}`}</Small>
              <Small>{`${issues.pending()} · ${names(r().pending)}`}</Small>
            </View>
          )}
        </If>
        <If when={n().total > 0}>
          <Small>{issues.implemented(n())}</Small>
        </If>
        <If when={waiting()}>
          <View class="gap-1">
            <Heading>{issues.why()}</Heading>
            <If when={!n().waits.length}>
              <Small>{issues.waitsNothing()}</Small>
            </If>
            <Each of={n().waits}>
              {(i) => (
                <Small>
                  {issues.waitsOn(
                    props.view.nodes[i()].agenda,
                    stateName(props.view.nodes[i()].status, props.view.statusField),
                  )}
                </Small>
              )}
            </Each>
          </View>
        </If>
        <Relations title={issues.prerequisites()} ids={props.info.prerequisites} view={props.view} />
        <Relations title={issues.blocks()} ids={props.info.blocks} view={props.view} />
        <If when={props.info.ignored.length > 0}>
          <View class="gap-1">
            <Heading>{issues.ignored()}</Heading>
            <Each of={props.info.ignored}>
              {(r) => (
                <View>
                  <Action
                    label={props.view.nodes[r().node].title}
                    onPress={() => selectedIssue.set(props.view.nodes[r().node].key)}
                  />
                  <Each of={r().notes}>{(note) => <Small>{note()}</Small>}</Each>
                </View>
              )}
            </Each>
          </View>
        </If>
        <If when={n().notes.length > 0 && !props.info.ignored.some((i) => i.notes.length)}>
          <View class="gap-1">
            <Heading>{issues.notes()}</Heading>
            <Each of={n().notes}>{(note) => <Small>{note()}</Small>}</Each>
          </View>
        </If>
      </View>
    </Scroll>
  );
}
