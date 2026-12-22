"""Shared Blender 4.x+ export pipeline, CLI argument parser, game check runner, and deterministic zip packager."""

from __future__ import annotations

import argparse
from dataclasses import dataclass, field
import math
import os
import subprocess
from typing import Any, Callable, Sequence
import zipfile

from .material_yaml import (
    ImportSidecarSpec,
    extract_principled_material,
    render_import_yaml,
    write_material_sidecars,
)
from .preflight import PreflightReport, run_blender_preflight, sync_blender_pose_markers

# Fixed DOS timestamp (2026-01-01 00:00:00) for reproducible add-on zip builds.
_DETERMINISTIC_ZIP_DATE = (2026, 1, 1, 0, 0, 0)


@dataclass
class ExportConfig:
    """Configuration for a single NSGo glTF/GLB export run."""

    output: str
    input_file: str = ""
    scale: float = 1.0
    material_yaml: bool = False
    material_dir: str = ""
    import_yaml: bool = False
    resource_root: str = ""
    strict: bool = False
    auto_fix: bool = True
    selected_only: bool = False
    draco: bool = False
    game_check: str = ""
    game_bin: str = "game"


@dataclass
class ExportResult:
    """Outcome returned by ``export_scene``."""

    output_glb: str
    preflight: PreflightReport
    material_files: dict[str, str] = field(default_factory=dict)
    import_file: str = ""
    game_check_returncode: int | None = None
    game_check_output: str = ""


def build_gltf_export_kwargs(output_path: str, *, selected_only: bool = False, draco: bool = False) -> dict[str, Any]:
    """Return canonical ``bpy.ops.export_scene.gltf`` keyword arguments matching NSGo conventions."""
    return {
        "filepath": output_path,
        "export_format": "GLB",
        "use_selection": bool(selected_only),
        "export_yup": True,
        "export_apply": True,
        "export_texcoords": True,
        "export_normals": True,
        "export_tangents": True,
        "export_skins": True,
        "export_all_influences": False,
        "export_animations": True,
        "export_force_sampling": True,
        "export_extras": True,
        "export_draco_mesh_compression_enable": bool(draco),
    }


def run_game_check(
    project_dir: str,
    *,
    game_bin: str = "game",
    runner: Callable[..., subprocess.CompletedProcess[str]] | None = None,
) -> tuple[int, str]:
    """Run ``game check`` inside ``project_dir`` and return ``(returncode, combined_output)``."""
    if not project_dir or not project_dir.strip():
        raise ValueError("project_dir must not be empty")
    exec_fn = runner or subprocess.run
    proc = exec_fn(
        [game_bin, "check"],
        cwd=project_dir,
        capture_output=True,
        text=True,
        check=False,
    )
    output = (proc.stdout or "") + (proc.stderr or "")
    return int(proc.returncode), output.strip()


def _import_external_source(bpy_module: Any, input_file: str, scale: float) -> None:
    """Import an external FBX or OBJ file into an empty Blender scene for batch conversion."""
    if not math.isfinite(float(scale)) or float(scale) <= 0.0:
        raise ValueError(f"--scale must be finite and > 0, got {scale!r}")
    bpy_module.ops.wm.read_factory_settings(use_empty=True)
    ext = os.path.splitext(input_file)[1].lower()
    if ext == ".fbx":
        bpy_module.ops.import_scene.fbx(
            filepath=input_file,
            use_anim=True,
            ignore_leaf_bones=True,
            automatic_bone_orientation=True,
        )
    elif ext == ".obj":
        bpy_module.ops.wm.obj_import(
            filepath=input_file,
            forward_axis="NEGATIVE_Z",
            up_axis="Y",
        )
    else:
        raise ValueError(f"unsupported --input format {ext!r}; expected .fbx or .obj")

    if scale != 1.0:
        bpy_module.ops.object.select_all(action="SELECT")
        for obj in bpy_module.context.selected_objects:
            if obj.parent is None:
                obj.scale = tuple(s * scale for s in obj.scale)
        bpy_module.ops.object.transform_apply(location=False, rotation=True, scale=True)


def _infer_resource_root(output_path: str, explicit_root: str) -> str:
    if explicit_root:
        return os.path.abspath(explicit_root)
    cur = os.path.abspath(os.path.dirname(output_path))
    while True:
        if os.path.basename(cur) == "resources":
            return cur
        parent = os.path.dirname(cur)
        if parent == cur:
            break
        cur = parent
    return os.path.abspath(os.path.dirname(output_path))


def _collect_export_materials(
    bpy_module: Any,
    objects: Sequence[Any],
    *,
    selected_only: bool,
) -> list[Any]:
    """Return materials used by exported objects (or all used scene materials when not selected_only)."""
    if not selected_only:
        return [
            mat
            for mat in getattr(bpy_module.data, "materials", ())
            if mat is not None and getattr(mat, "users", 1) > 0
        ]
    seen: set[int] = set()
    mats: list[Any] = []
    for obj in objects:
        for slot in getattr(obj, "material_slots", ()) or ():
            mat = getattr(slot, "material", None)
            if mat is not None and id(mat) not in seen:
                seen.add(id(mat))
                mats.append(mat)
        data = getattr(obj, "data", None)
        for mat in getattr(data, "materials", ()) or ():
            if mat is not None and id(mat) not in seen:
                seen.add(id(mat))
                mats.append(mat)
    return mats


def export_scene(
    config: ExportConfig,
    *,
    bpy_module: Any = None,
    check_runner: Callable[..., subprocess.CompletedProcess[str]] | None = None,
) -> ExportResult:
    """Execute the full NSGo Bridge export pipeline inside Blender (or with a mock bpy)."""
    if not math.isfinite(float(config.scale)) or float(config.scale) <= 0.0:
        raise ValueError(f"--scale must be finite and > 0, got {config.scale!r}")

    if bpy_module is None:
        import bpy as bpy_module  # type: ignore[import-not-found]

    if config.input_file:
        _import_external_source(bpy_module, config.input_file, config.scale)

    scene = bpy_module.context.scene
    objects = (
        list(bpy_module.context.selected_objects)
        if config.selected_only
        else list(bpy_module.data.objects)
    )
    actions = list(bpy_module.data.actions)

    # Sync pose markers to action["events"] even when auto_fix is disabled;
    # when auto_fix=True, run_blender_preflight performs the sync once and logs it.
    if not config.auto_fix:
        sync_blender_pose_markers(scene, actions)

    report = run_blender_preflight(
        scene,
        objects,
        actions,
        auto_fix=config.auto_fix,
        export_yup=True,
        bpy_module=bpy_module,
    )
    if not report.ok(strict=config.strict):
        raise RuntimeError(f"NSGo pre-flight failed:\n{report.format_text()}")

    out_glb = os.path.abspath(config.output)
    os.makedirs(os.path.dirname(out_glb), exist_ok=True)

    kwargs = build_gltf_export_kwargs(
        out_glb,
        selected_only=config.selected_only,
        draco=config.draco,
    )
    bpy_module.ops.export_scene.gltf(**kwargs)

    resource_root = _infer_resource_root(out_glb, config.resource_root)
    result = ExportResult(output_glb=out_glb, preflight=report)

    if config.material_yaml:
        mat_dir = config.material_dir or os.path.join(os.path.dirname(out_glb), "materials")
        export_mats = _collect_export_materials(
            bpy_module,
            objects,
            selected_only=config.selected_only,
        )
        specs = [
            extract_principled_material(mat, resource_root=resource_root, bpy_module=bpy_module)
            for mat in export_mats
        ]
        if specs:
            result.material_files = write_material_sidecars(
                specs,
                mat_dir,
                resource_root=resource_root,
            )

    if config.import_yaml:
        fps = float(scene.render.fps) / float(scene.render.fps_base or 1.0)
        sidecar = ImportSidecarSpec(
            animations=bool(actions),
            fps=fps if actions else 0.0,
            materials=dict(result.material_files),
        )
        import_path = out_glb + ".import.yaml"
        with open(import_path, "w", encoding="utf-8", newline="\n") as fh:
            fh.write(render_import_yaml(sidecar, resource_root=resource_root))
        result.import_file = import_path

    if config.game_check:
        rc, out = run_game_check(
            config.game_check,
            game_bin=config.game_bin,
            runner=check_runner,
        )
        result.game_check_returncode = rc
        result.game_check_output = out
        if rc != 0:
            raise RuntimeError(f"game check failed (exit {rc}):\n{out}")

    return result


def build_addon_zip(
    output_zip_path: str,
    *,
    package_dir: str | None = None,
    legacy: bool = False,
) -> str:
    """Package ``tools/blender/nsgo_bridge/`` into a deterministic installable zip.

    By default (``legacy=False``), places ``blender_manifest.toml`` and module
    files at the ZIP root as required by Blender 4.2+ Extensions (*Get Extensions
    -> Install from Disk*). Pass ``legacy=True`` for Blender 4.0-4.1 legacy
    add-on zip layout (nested under ``nsgo_bridge/``).
    """
    src_dir = os.path.abspath(package_dir or os.path.dirname(__file__))
    out_zip = os.path.abspath(output_zip_path)
    os.makedirs(os.path.dirname(out_zip) or ".", exist_ok=True)

    include_files: list[str] = []
    for root, dirs, files in os.walk(src_dir):
        dirs[:] = sorted(d for d in dirs if d not in ("__pycache__", "tests", ".pytest_cache"))
        for fname in sorted(files):
            if fname.endswith((".py", ".toml")):
                include_files.append(os.path.join(root, fname))

    include_files.sort()
    with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        for full_path in include_files:
            rel = os.path.relpath(full_path, src_dir).replace(os.sep, "/")
            arcname = f"nsgo_bridge/{rel}" if legacy else rel
            with open(full_path, "rb") as fh:
                payload = fh.read()
            info = zipfile.ZipInfo(filename=arcname, date_time=_DETERMINISTIC_ZIP_DATE)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.external_attr = 0o644 << 16
            zf.writestr(info, payload)
    return out_zip


def parse_cli_args(argv: Sequence[str]) -> argparse.Namespace:
    """Parse CLI arguments passed after ``--`` to ``tools/blender/export_glb.py``."""
    args = list(argv)
    if "--" in args:
        args = args[args.index("--") + 1 :]

    parser = argparse.ArgumentParser(
        prog="export_glb.py",
        description="Headless NSGo Bridge Blender exporter (.blend/.fbx/.obj -> .glb + sidecars).",
    )
    parser.add_argument("--output", "-o", default="", help="Output .glb file path.")
    parser.add_argument("--input", "-i", default="", help="Optional external .fbx or .obj source to convert.")
    parser.add_argument("--scale", type=float, default=1.0, help="Uniform scale applied on --input import (e.g. 0.01 for cm->m).")
    parser.add_argument("--material-yaml", action="store_true", help="Emit deterministic .material.yaml sidecars.")
    parser.add_argument("--material-dir", default="", help="Directory for emitted .material.yaml files.")
    parser.add_argument("--import-yaml", action="store_true", help="Emit a deterministic .glb.import.yaml sidecar.")
    parser.add_argument("--resource-root", default="", help="Asset root directory for relative sidecar paths.")
    parser.add_argument("--strict", action="store_true", help="Treat pre-flight warnings as errors.")
    parser.add_argument("--no-auto-fix", action="store_true", help="Disable automatic unit/transform/normal/weight fixes.")
    parser.add_argument("--selected-only", action="store_true", help="Export only selected objects.")
    parser.add_argument("--draco", action="store_true", help="Enable Draco mesh compression.")
    parser.add_argument("--game-check", default="", help="Project directory in which to run `game check` after export.")
    parser.add_argument("--game-bin", default="game", help="Path or command name of the NSGo `game` CLI.")
    parser.add_argument("--package-addon", default="", help="Build an installable nsgo_bridge.zip at this path and exit.")
    parser.add_argument("--legacy-zip", action="store_true", help="Package nsgo_bridge/ subfolder layout for Blender 4.0-4.1 legacy Add-ons install.")
    return parser.parse_args(args)
