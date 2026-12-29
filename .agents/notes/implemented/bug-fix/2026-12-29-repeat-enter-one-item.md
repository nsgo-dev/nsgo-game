# Agent Note: A second Enter leaves the next item alone

Status: implemented

## Problem

Since NSGo v0.8.0 a `core.Dynamic` that runs again hands its views, and the keyboard focus on them, to the ones that take their places: a view with a `TestID` to the one with the same `TestID`, any other to the next of its kind. The editor's lists name their rows' buttons by index, so after one item was removed the focus sat on the next item's button, and a second Enter removed that item as well. It sent a second queued request and closed a second scene the same way.

## Decision

A button that takes an item out of a rebuilt list carries a `TestID` no other item can take over, so the focus leaves with the item, as it did before v0.8.0:

- the item's own identity, where it has one the program keeps unique: an ID, a path, a layer's bit, or a name `pkg/project` refuses to repeat;
- otherwise its index and the list's length, from `countedID`. Taking an item out changes the length, so this also holds for equal items, such as three bursts with the same values;
- where one card shows the first item of a list (a proposed fix, a task's detail, a disk conflict), the row around its buttons carries the item's identity, and the buttons keep their `TestID`s.

Closing a scene tab follows the same rule: the focus leaves the tab bar rather than moving to the next tab's close button.

`TestRepeatedEnterActsOnOneItem` holds a case for each of these lists. A new list with such a button gets a case there.

## Alternatives considered

- Give each item without an ID a generated one on its view model. Bursts, tracks and effects are plain values that every edit and undo copies, so each list would need a parallel one of IDs kept in step with it.
- Key the rows with `core.Each`. It needs the same identity, and rebuilds each list's code.
- Move the focus to a chosen neighbour. That is the fault itself: Enter would act on an item nobody chose.

## Consequences

A `TestID` from `countedID` changes when an item is added or removed, so a test names the length it expects, such as `perm-rule-6-remove-of-8`. Edits and moves keep it, and with it the focus.
