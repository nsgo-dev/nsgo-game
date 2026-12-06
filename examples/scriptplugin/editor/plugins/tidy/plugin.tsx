import { Text, View } from "nsgo";
import {
  component,
  moveObject,
  object,
  registerCommand,
  registerContextAction,
  registerPanel,
  selection,
  setComponentField,
} from "editor";

registerPanel("selection-info", "Selection Info", "right", () => {
  const ids = selection();
  if (ids.length === 0) {
    return <Text testID="tidy-selection-summary">No objects selected</Text>;
  }
  const rows = ids.map((id) => {
    const obj = object(id);
    if (!obj) {
      return <Text key={id}>{id}</Text>;
    }
    const label = obj.name ? `${obj.name} (${obj.id})` : obj.id;
    return (
      <Text key={id} testID={`tidy-selection-row-${id}`}>
        {`${label}: (${Math.round(obj.x)}, ${Math.round(obj.y)})`}
      </Text>
    );
  });
  return (
    <View testID="tidy-selection-list">
      <Text testID="tidy-selection-summary">{`Selected: ${ids.length}`}</Text>
      {rows}
    </View>
  );
});

registerCommand("snap-to-grid", "Snap Selection to 8px Grid", () => {
  for (const id of selection()) {
    const obj = object(id);
    if (!obj) continue;
    moveObject(id, Math.round(obj.x / 8) * 8, Math.round(obj.y / 8) * 8);
  }
});

registerCommand("heal-selection", "Heal Selection", () => {
  for (const id of selection()) {
    const health = component(id, "health");
    if (!health || typeof health.hp !== "number") continue;
    const max = typeof health.max === "number" ? health.max : health.hp + 1;
    const next = Math.min(max, health.hp + 1);
    setComponentField(id, "health", "hp", next);
  }
});

registerContextAction("object", "move-origin", "Move to Origin", (ref) => {
  if (ref.objectId) {
    moveObject(ref.objectId, 0, 0);
  }
});
