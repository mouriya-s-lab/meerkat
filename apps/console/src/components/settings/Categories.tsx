import { Text, View } from "nsh";
import { Button } from "nsh/base";
import type { SettingsCategory } from "meerkat-native";
import { say } from "../../i18n";
import { categoryName } from "../../i18n/settings";
import { category } from "../../state/settings";

export function Categories(props: { categories: SettingsCategory[] }) {
  return <View class="gap-1 p-2">
    <Each of={props.categories} key={c => c.id}>{c => <Button testID={`settings-category-${c().id}`}
      selected={category() === c().id} accessibilityLabel={categoryName(c().id)} onPress={() => category.set(c().id)}
      class="min-h-(--row) flex-row items-center gap-1 rounded-(--radius-control) px-2 hover:bg-accent selected:bg-nav-selected">
      <Text class="flex-1 text-(length:--text-body) font-medium text-foreground">{categoryName(c().id)}</Text>
      <If when={c().older}><Text accessibilityLabel={say("使用较旧版本", "Older version")} class="text-warn-text">△</Text></If>
      <If when={c().dirty > 0}><Text testID={`settings-dirty-${c().id}`} class="text-(length:--text-small) tabular-nums text-run-text">{`● ${c().dirty}`}</Text></If>
      <If when={c().errors > 0}><Text testID={`settings-errors-${c().id}`} class="rounded-(--radius-chip) bg-fail-subtle px-1 text-(length:--text-small) tabular-nums text-fail-text">{String(c().errors)}</Text></If>
    </Button>}</Each>
  </View>;
}
