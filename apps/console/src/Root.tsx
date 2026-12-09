import { Text, View } from "nsh";
import { configError, shell } from "./i18n/common";
import { meerkat, phase, revision, start } from "./state/console";

export function Root() {
  void start();
  return (
    <View class="flex-1 bg-background">
      <Text>
        {(() => {
          const current = phase();
          if (current.kind === "loading") return shell.loadingConfig();
          if (current.kind === "failed") return configError(current.error);
          revision();
          const project = meerkat.source("project");
          return `project loaded ${project.loaded} at ${project.at ?? "never"}`;
        })()}
      </Text>
    </View>
  );
}
