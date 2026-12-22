#!/usr/bin/env python3
"""Headless CLI entrypoint for NSGo Bridge Blender exports and add-on packaging.

Examples:
    blender --background art/hero.blend --python tools/blender/export_glb.py -- \\
        --output resources/models/hero.glb --material-yaml --import-yaml --game-check .

    blender --background --python tools/blender/export_glb.py -- \\
        --input art/character.fbx --scale 0.01 --output resources/models/character.glb

    python3 tools/blender/export_glb.py --package-addon dist/nsgo_bridge.zip
"""

from __future__ import annotations

import os
import sys

# Ensure sibling package `nsgo_bridge` is importable when Blender invokes this script directly.
_SCRIPT_DIR = os.path.dirname(os.path.abspath(__file__))
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from nsgo_bridge.exporter import ExportConfig, build_addon_zip, export_scene, parse_cli_args


def main(argv: list[str] | None = None) -> int:
    ns = parse_cli_args(sys.argv[1:] if argv is None else argv)

    if ns.package_addon:
        out_zip = build_addon_zip(ns.package_addon, legacy=ns.legacy_zip)
        print(f"Packaged NSGo Bridge add-on: {out_zip}")
        return 0

    if not ns.output:
        print("error: --output <out.glb> is required", file=sys.stderr)
        return 2

    cfg = ExportConfig(
        output=ns.output,
        input_file=ns.input,
        scale=ns.scale,
        material_yaml=ns.material_yaml,
        material_dir=ns.material_dir,
        import_yaml=ns.import_yaml,
        resource_root=ns.resource_root,
        strict=ns.strict,
        auto_fix=not ns.no_auto_fix,
        selected_only=ns.selected_only,
        draco=ns.draco,
        game_check=ns.game_check,
        game_bin=ns.game_bin,
    )
    try:
        result = export_scene(cfg)
    except Exception as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    print(f"Exported GLB: {result.output_glb}")
    if result.preflight.fixes_applied:
        for fix in result.preflight.fixes_applied:
            print(f"  fix: {fix}")
    if result.material_files:
        for name, rel in sorted(result.material_files.items()):
            print(f"  material: {name} -> {rel}")
    if result.import_file:
        print(f"  import sidecar: {result.import_file}")
    if result.game_check_returncode is not None:
        print(f"  game check: exit {result.game_check_returncode}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
