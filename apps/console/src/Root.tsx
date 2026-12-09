import { type JSX, Text, View } from "nsh";
import { TitleBar } from "nsh/base";
import { configError, shell } from "./i18n/common";
import { installCommands } from "./state/commands";
import { phase, start } from "./state/console";
import { Shell } from "./components/Shell";

function Centered(props: { children: JSX.Element }) {
  return (
    <View class="flex-1 bg-background font-sans">
      <TitleBar class="h-(--toolbar)" />
      <View class="flex-1 items-center justify-center px-8">{props.children}</View>
    </View>
  );
}

export function Root() {
  installCommands();
  void start();
  return (
    <If
      when={phase().kind === "ready"}
      else={
        <Centered>
          <If when={phase().kind === "failed" ? phase() : null} else={<Text class="text-muted-foreground">{shell.loadingConfig()}</Text>}>
            {(failed) => (
              <View testID="config-error" selectable class="w-[70%] max-w-[630px] gap-2 rounded-(--radius-panel) border border-destructive bg-card p-6">
                <Text class="text-lg font-semibold tracking-[-0.02em] text-destructive">{shell.configError()}</Text>
                <Text class="text-sm text-card-foreground">
                  {(() => {
                    const current = failed();
                    return current.kind === "failed" ? configError(current.error) : "";
                  })()}
                </Text>
                <Text class="text-sm text-muted-foreground">{shell.configHint()}</Text>
              </View>
            )}
          </If>
        </Centered>
      }
    >
      <Shell />
    </If>
  );
}
