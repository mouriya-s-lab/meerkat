import { computed, effect, Text, untracked, View } from "nsh";
import { Log } from "meerkat-native";
import { parts } from "../../i18n/common";
import { logText } from "../../i18n/log";
import { loadLog, meerkat, revision } from "../../state/console";
import type { OpenSession } from "../../state/nav";
import { TextButton } from "../ui";
import { LogBody } from "./LogBody";

export function SessionLog(props: { session: OpenSession; onlyErrors?: boolean }) {
  const program = computed(() => props.session.program);
  const id = computed(() => props.session.id);
  effect(() => {
    const session = { program: program(), id: id() };
    untracked(() => {
      const { state } = Log.view(meerkat, session.program, session.id);
      if (!state.loaded && !state.loading && !state.error) void loadLog(session);
    });
  });
  const view = computed(() => {
    revision();
    return Log.view(meerkat, program(), id());
  });
  return (
    <If when={view().state.error} else={
      <If when={view().log} else={<Text class="select-text text-ink-3">{logText.parsing()}</Text>}>
        {(log) => <LogBody log={log()} onlyErrors={props.onlyErrors} />}
      </If>
    }>
      {(error) => (
        <View class="flex-row items-start gap-2">
          <Text class="select-text flex-1 text-fail-text">{logText.recordFailed(error())}</Text>
          <TextButton label={parts.retry()} onPress={() => void loadLog(props.session)} />
        </View>
      )}
    </If>
  );
}
