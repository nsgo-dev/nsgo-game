package editor

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// maxAssetsPlanBytes bounds the assets.plan.yaml the editor reads before generating or picking an asset.
const maxAssetsPlanBytes = 1 << 20 // 1 MiB

// assetsPlanPicked is the plan status of an item whose generated candidate a person picked.
const assetsPlanPicked = "picked"

// readProjectAssetsPlan reads and validates the project's assets.plan.yaml under root. It returns nil data and plan when the project has none.
func readProjectAssetsPlan(root string) ([]byte, *project.AssetsPlan, error) {
	existed, data, err := readOptionalBoundedFile(filepath.Join(root, project.AssetsPlanFileName), maxAssetsPlanBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("editor: read %s: %w", project.AssetsPlanFileName, err)
	}
	if !existed {
		return nil, nil, nil
	}
	plan, err := project.ParseAssetsPlan(data)
	if err != nil {
		return nil, nil, fmt.Errorf("editor: fix %s: %w", project.AssetsPlanFileName, err)
	}
	return data, plan, nil
}

// assetsPlanTargets reports whether a plan item's target names one of the clean project-relative paths targets.
func assetsPlanTargets(item project.AssetsPlanItem, targets ...string) bool {
	return slices.Contains(targets, path.Clean(item.Target))
}

// checkAssetsPlanApproval refuses generating targets, the paths one request writes, when the project's assets.plan.yaml plans any of them in a batch whose spending is pending or rejected. A target the plan does not list, or a project without a plan, is not restricted.
func checkAssetsPlanApproval(root string, targets ...string) error {
	_, plan, err := readProjectAssetsPlan(root)
	if err != nil || plan == nil {
		return err
	}
	for _, b := range plan.Batches {
		if b.Approved() {
			continue
		}
		for _, it := range b.Assets {
			if assetsPlanTargets(it, targets...) {
				return fmt.Errorf("editor: %s plans %s in batch %q, whose approval is %s; ask %s to approve the batch (approvalState: approved) before generating it", project.AssetsPlanFileName, path.Clean(it.Target), b.ID, b.ApprovalState, b.Approval)
			}
		}
	}
	return nil
}

// assetsPlanPickChange returns the change to the project's assets.plan.yaml that marks every item targeting one of written, the files the pick writes, as picked, so the pick and the plan update are one undoable step. It returns nil when the project has no plan, no item targets those files, or every such item is already picked or imported.
func assetsPlanPickChange(root string, written ...string) (*pickedFileChange, error) {
	data, plan, err := readProjectAssetsPlan(root)
	if err != nil || plan == nil {
		return nil, err
	}
	before := map[string]string{}
	for _, b := range plan.Batches {
		for _, it := range b.Assets {
			if assetsPlanTargets(it, written...) && it.Status != assetsPlanPicked && it.Status != "imported" {
				before[it.ID] = it.Status
			}
		}
	}
	if len(before) == 0 {
		return nil, nil
	}
	after, err := setAssetsPlanStatuses(data, before, func(string) string { return assetsPlanPicked })
	if err != nil {
		return nil, err
	}
	return &pickedFileChange{
		rel:          project.AssetsPlanFileName,
		abs:          filepath.Join(root, project.AssetsPlanFileName),
		beforeExists: true,
		beforeBytes:  data,
		afterBytes:   after,
		planStatuses: before,
	}, nil
}

// assetsPlanUnpickBytes returns the project's current assets.plan.yaml and the same document with each item in before that still reads picked given back its status from before the pick. Other edits made to the plan since the pick are kept. ok is false when the plan is gone or no item still reads picked.
func assetsPlanUnpickBytes(root string, before map[string]string) (cur, restore []byte, ok bool, err error) {
	data, plan, err := readProjectAssetsPlan(root)
	if err != nil || plan == nil {
		return nil, nil, false, err
	}
	still := map[string]string{}
	for _, b := range plan.Batches {
		for _, it := range b.Assets {
			if status, picked := before[it.ID]; picked && it.Status == assetsPlanPicked {
				still[it.ID] = status
			}
		}
	}
	if len(still) == 0 {
		return nil, nil, false, nil
	}
	restore, err = setAssetsPlanStatuses(data, still, func(id string) string { return still[id] })
	if err != nil {
		return nil, nil, false, err
	}
	return data, restore, true, nil
}

// setAssetsPlanStatuses sets the status of each item in ids to status(id), in id order, keeping the plan's comments and layout.
func setAssetsPlanStatuses(data []byte, ids map[string]string, status func(id string) string) ([]byte, error) {
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	out := data
	for _, id := range keys {
		next, err := project.UpdateAssetsPlanItem(out, id, func(it *project.AssetsPlanItem) { it.Status = status(id) })
		if err != nil {
			return nil, fmt.Errorf("editor: update %s: %w", project.AssetsPlanFileName, err)
		}
		out = next
	}
	return out, nil
}
