"""Blender 4.x+ 3D Viewport N-panel UI and operators for NSGo Bridge."""

from __future__ import annotations

import math
from typing import Any

from .exporter import ExportConfig, export_scene
from .preflight import (
    COLLIDER_SHAPES,
    build_collider_extras,
    build_collider_name,
    build_lod_name,
    build_socket_extras,
    build_socket_name,
    run_blender_preflight,
    sync_blender_pose_markers,
)

try:
    import bpy  # type: ignore[import-not-found]
    from bpy.props import (  # type: ignore[import-not-found]
        BoolProperty,
        EnumProperty,
        FloatProperty,
        StringProperty,
    )
    from bpy.types import Operator, Panel, PropertyGroup  # type: ignore[import-not-found]
except ImportError:  # pragma: no cover - allows importing pure-Python submodules outside Blender
    bpy = None
    Operator = object  # type: ignore[assignment,misc]
    Panel = object  # type: ignore[assignment,misc]
    PropertyGroup = object  # type: ignore[assignment,misc]


def _parse_float_csv(raw: str) -> list[float]:
    vals: list[float] = []
    for part in raw.split(","):
        s = part.strip()
        if not s:
            continue
        vals.append(float(s))
    return vals


def _parse_tag_csv(raw: str) -> list[str]:
    return [part.strip() for part in raw.split(",") if part.strip()]


if bpy is not None:

    class NSGoBridgeSceneProps(PropertyGroup):
        """Per-scene settings shown in the NSGo Bridge N-panel."""

        output_path: StringProperty(
            name="Output GLB",
            description="Target .glb file path inside your project's resources/ folder",
            default="//../resources/models/model.glb",
            subtype="FILE_PATH",
        )
        project_dir: StringProperty(
            name="Project Dir",
            description="NSGo game project root for optional `game check` validation",
            default="//..",
            subtype="DIR_PATH",
        )
        emit_material_yaml: BoolProperty(
            name="Emit .material.yaml",
            description="Write deterministic .material.yaml sidecars alongside the exported GLB",
            default=False,
        )
        emit_import_yaml: BoolProperty(
            name="Emit .import.yaml",
            description="Write a deterministic .glb.import.yaml sidecar alongside the exported GLB",
            default=False,
        )
        auto_fix: BoolProperty(
            name="Auto-Fix Pre-Flight",
            description="Automatically set Metric 1.0 units, apply scale, recalculate normals, limit 4 weights, and sync Pose Markers",
            default=True,
        )
        strict_preflight: BoolProperty(
            name="Strict Mode",
            description="Fail export when any pre-flight warning remains",
            default=False,
        )
        run_game_check: BoolProperty(
            name="Run game check",
            description="Run `game check` in Project Dir after exporting",
            default=False,
        )
        selected_only: BoolProperty(
            name="Selected Only",
            description="Export only selected objects",
            default=False,
        )

        # Collider authoring fields
        collider_shape: EnumProperty(
            name="Shape",
            items=[(s, s.title(), f"{s} collider") for s in COLLIDER_SHAPES],
            default="box",
        )
        collider_draw: BoolProperty(
            name="Draw Visually",
            description="Keep the mesh visible instead of marking it collider-only (-*colonly)",
            default=False,
        )
        collider_trigger: BoolProperty(
            name="Trigger",
            description="Mark collider as a sensor/trigger volume",
            default=False,
        )
        collider_tag: StringProperty(
            name="Tag",
            description="Optional physics collider tag",
            default="",
        )
        collider_friction: FloatProperty(name="Friction", default=0.5, min=0.0, max=10.0)
        collider_restitution: FloatProperty(name="Restitution", default=0.0, min=0.0, max=1.0)

        # LOD chain fields
        lod_base_name: StringProperty(
            name="LOD Base",
            description="Base name for <Base>_LOD0, <Base>_LOD1, ...",
            default="Prop",
        )
        lod_screen_coverage: StringProperty(
            name="Screen Coverage",
            description="Comma-separated MSFT_screencoverage thresholds in [0, 1] (e.g. 0.5, 0.2, 0.05)",
            default="0.5, 0.2, 0.05",
        )

        # Socket authoring fields
        socket_name: StringProperty(
            name="Socket Name",
            description="Normalized attachment socket name (creates Socket_<Name>)",
            default="HandR",
        )
        socket_style: EnumProperty(
            name="Naming",
            items=[
                ("prefix", "Socket_<Name>", "Prefix naming convention"),
                ("suffix", "<Name>-socket", "Suffix naming convention"),
            ],
            default="prefix",
        )
        socket_bone: StringProperty(
            name="Bone",
            description="Optional parent bone name recorded in extras.socket.bone",
            default="",
        )
        socket_tags: StringProperty(
            name="Tags",
            description="Comma-separated tags (e.g. weapon, right_hand)",
            default="weapon",
        )

    class NSGO_OT_run_preflight(Operator):
        bl_idname = "nsgo_bridge.run_preflight"
        bl_label = "Run Pre-Flight Check"
        bl_description = "Validate NSGo units, scale, normals, 4-bone weights, and Pose Markers"

        def execute(self, context: Any) -> set[str]:
            props = context.scene.nsgo_bridge
            report = run_blender_preflight(
                context.scene,
                list(bpy.data.objects),
                list(bpy.data.actions),
                auto_fix=props.auto_fix,
                export_yup=True,
                bpy_module=bpy,
            )
            level = "INFO" if report.ok(strict=props.strict_preflight) else "WARNING"
            self.report({level}, report.format_text().splitlines()[0])
            return {"FINISHED"}

    class NSGO_OT_sync_pose_markers(Operator):
        bl_idname = "nsgo_bridge.sync_pose_markers"
        bl_label = "Sync Pose Markers -> events"
        bl_description = "Convert Blender Action Pose Markers into action['events'] for glTF extras.events"

        def execute(self, context: Any) -> set[str]:
            count = sync_blender_pose_markers(context.scene, list(bpy.data.actions))
            self.report({"INFO"}, f"Synced Pose Markers on {count} action(s).")
            return {"FINISHED"}

    class NSGO_OT_set_collider(Operator):
        bl_idname = "nsgo_bridge.set_collider"
        bl_label = "Tag Selected as Collider"
        bl_description = "Apply NSGo collider suffix and extras.collider metadata to selected objects"

        def execute(self, context: Any) -> set[str]:
            props = context.scene.nsgo_bridge
            objs = list(context.selected_objects)
            if not objs:
                self.report({"WARNING"}, "Select one or more objects first.")
                return {"CANCELLED"}
            for obj in objs:
                obj.name = build_collider_name(obj.name, props.collider_shape, draw=props.collider_draw)
                obj["collider"] = build_collider_extras(
                    props.collider_shape,
                    draw=props.collider_draw,
                    trigger=props.collider_trigger,
                    tag=props.collider_tag,
                    friction=props.collider_friction,
                    restitution=props.collider_restitution,
                )
            self.report({"INFO"}, f"Configured {len(objs)} collider object(s).")
            return {"FINISHED"}

    class NSGO_OT_setup_lod_chain(Operator):
        bl_idname = "nsgo_bridge.setup_lod_chain"
        bl_label = "Configure LOD Chain"
        bl_description = "Rename selected objects to <Base>_LOD0..N and write MSFT_screencoverage"

        def execute(self, context: Any) -> set[str]:
            props = context.scene.nsgo_bridge
            objs = list(context.selected_objects)
            if not objs:
                self.report({"WARNING"}, "Select LOD objects ordered from finest to coarsest.")
                return {"CANCELLED"}
            # Sort deterministically by active first, then descending vertex count.
            active = context.active_object

            def _vert_count(o: Any) -> int:
                if getattr(o, "type", "") == "MESH" and getattr(o, "data", None) is not None:
                    return len(o.data.vertices)
                return 0

            objs.sort(key=lambda o: (0 if o == active else 1, -_vert_count(o), o.name))
            base = props.lod_base_name.strip() or (active.name if active else objs[0].name)
            for idx, obj in enumerate(objs):
                obj.name = build_lod_name(base, idx)

            try:
                cov = _parse_float_csv(props.lod_screen_coverage)
                for val in cov:
                    if not math.isfinite(val) or not (0.0 <= val <= 1.0):
                        raise ValueError(f"screen coverage {val!r} must be finite and in [0, 1]")
            except ValueError as exc:
                self.report({"ERROR"}, f"Invalid screen coverage list: {exc}")
                return {"CANCELLED"}
            if cov:
                objs[0]["MSFT_screencoverage"] = cov[: len(objs)]
            self.report({"INFO"}, f"Configured {len(objs)} LOD level(s) for {base}.")
            return {"FINISHED"}

    class NSGO_OT_create_socket(Operator):
        bl_idname = "nsgo_bridge.create_socket"
        bl_label = "Create Socket Empty"
        bl_description = "Create a socket Empty with Socket_* naming and extras.socket metadata"

        def execute(self, context: Any) -> set[str]:
            props = context.scene.nsgo_bridge
            name = props.socket_name.strip()
            if not name:
                self.report({"ERROR"}, "Socket name must not be empty.")
                return {"CANCELLED"}
            obj_name = build_socket_name(name, style=props.socket_style)
            cursor_loc = context.scene.cursor.location.copy()
            empty = bpy.data.objects.new(obj_name, None)
            empty.empty_display_type = "ARROWS"
            empty.empty_display_size = 0.2
            context.collection.objects.link(empty)

            bone_name = props.socket_bone.strip()
            active = context.active_object
            if active is not None:
                if active.type == "ARMATURE" and getattr(context, "active_pose_bone", None) is not None:
                    pb = context.active_pose_bone
                    empty.parent = active
                    empty.parent_type = "BONE"
                    empty.parent_bone = pb.name
                    if not bone_name:
                        bone_name = pb.name
                elif active != empty:
                    empty.parent = active

            # Place at the 3D cursor in world space after parenting so parented sockets do not offset twice.
            if empty.parent is not None:
                try:
                    if getattr(context, "view_layer", None) is not None:
                        context.view_layer.update()
                    empty.matrix_parent_inverse = empty.parent.matrix_world.inverted()
                except Exception:
                    pass
            empty.matrix_world.translation = cursor_loc

            # Blender's C IDPropertyGroup rejects list[str]; serialize tags as CSV which pkg/gltf/socket.go parses identically.
            empty["socket"] = build_socket_extras(
                name,
                bone=bone_name,
                tags=_parse_tag_csv(props.socket_tags),
                tags_as_csv=True,
            )
            self.report({"INFO"}, f"Created socket {obj_name}.")
            return {"FINISHED"}

    class NSGO_OT_export_glb(Operator):
        bl_idname = "nsgo_bridge.export_glb"
        bl_label = "Export GLB for NSGo"
        bl_description = "Run pre-flight, export deterministic .glb + optional sidecars, and optionally run game check"

        def execute(self, context: Any) -> set[str]:
            props = context.scene.nsgo_bridge
            if not getattr(bpy.data, "filepath", ""):
                if props.output_path.startswith("//") or (props.run_game_check and props.project_dir.startswith("//")):
                    self.report({"ERROR"}, "Save the .blend file first or enter an absolute Output GLB / Project Dir path.")
                    return {"CANCELLED"}
            out_path = bpy.path.abspath(props.output_path)
            proj_dir = bpy.path.abspath(props.project_dir) if props.run_game_check else ""
            cfg = ExportConfig(
                output=out_path,
                material_yaml=props.emit_material_yaml,
                import_yaml=props.emit_import_yaml,
                strict=props.strict_preflight,
                auto_fix=props.auto_fix,
                selected_only=props.selected_only,
                game_check=proj_dir,
            )
            try:
                res = export_scene(cfg, bpy_module=bpy)
            except Exception as exc:
                self.report({"ERROR"}, str(exc))
                return {"CANCELLED"}
            self.report({"INFO"}, f"Exported {res.output_glb}")
            return {"FINISHED"}

    class NSGO_PT_export_panel(Panel):
        bl_label = "NSGo Export & Pre-Flight"
        bl_idname = "NSGO_PT_export_panel"
        bl_space_type = "VIEW_3D"
        bl_region_type = "UI"
        bl_category = "NSGo Bridge"

        def draw(self, context: Any) -> None:
            layout = self.layout
            props = context.scene.nsgo_bridge
            layout.prop(props, "output_path")
            layout.prop(props, "project_dir")
            layout.prop(props, "auto_fix")
            layout.prop(props, "strict_preflight")
            layout.prop(props, "selected_only")
            layout.prop(props, "emit_material_yaml")
            layout.prop(props, "emit_import_yaml")
            layout.prop(props, "run_game_check")
            layout.operator(NSGO_OT_run_preflight.bl_idname)
            layout.operator(NSGO_OT_sync_pose_markers.bl_idname)
            layout.operator(NSGO_OT_export_glb.bl_idname)

    class NSGO_PT_collider_panel(Panel):
        bl_label = "Colliders"
        bl_idname = "NSGO_PT_collider_panel"
        bl_space_type = "VIEW_3D"
        bl_region_type = "UI"
        bl_category = "NSGo Bridge"

        def draw(self, context: Any) -> None:
            layout = self.layout
            props = context.scene.nsgo_bridge
            layout.prop(props, "collider_shape")
            layout.prop(props, "collider_draw")
            layout.prop(props, "collider_trigger")
            layout.prop(props, "collider_tag")
            layout.prop(props, "collider_friction")
            layout.prop(props, "collider_restitution")
            layout.operator(NSGO_OT_set_collider.bl_idname)

    class NSGO_PT_lod_panel(Panel):
        bl_label = "LOD Chain"
        bl_idname = "NSGO_PT_lod_panel"
        bl_space_type = "VIEW_3D"
        bl_region_type = "UI"
        bl_category = "NSGo Bridge"

        def draw(self, context: Any) -> None:
            layout = self.layout
            props = context.scene.nsgo_bridge
            layout.prop(props, "lod_base_name")
            layout.prop(props, "lod_screen_coverage")
            layout.operator(NSGO_OT_setup_lod_chain.bl_idname)

    class NSGO_PT_socket_panel(Panel):
        bl_label = "Sockets"
        bl_idname = "NSGO_PT_socket_panel"
        bl_space_type = "VIEW_3D"
        bl_region_type = "UI"
        bl_category = "NSGo Bridge"

        def draw(self, context: Any) -> None:
            layout = self.layout
            props = context.scene.nsgo_bridge
            layout.prop(props, "socket_name")
            layout.prop(props, "socket_style")
            layout.prop(props, "socket_bone")
            layout.prop(props, "socket_tags")
            layout.operator(NSGO_OT_create_socket.bl_idname)

    _CLASSES = (
        NSGoBridgeSceneProps,
        NSGO_OT_run_preflight,
        NSGO_OT_sync_pose_markers,
        NSGO_OT_set_collider,
        NSGO_OT_setup_lod_chain,
        NSGO_OT_create_socket,
        NSGO_OT_export_glb,
        NSGO_PT_export_panel,
        NSGO_PT_collider_panel,
        NSGO_PT_lod_panel,
        NSGO_PT_socket_panel,
    )
else:
    _CLASSES = ()


def register() -> None:
    if bpy is None:
        return
    for cls in _CLASSES:
        bpy.utils.register_class(cls)
    bpy.types.Scene.nsgo_bridge = bpy.props.PointerProperty(type=NSGoBridgeSceneProps)


def unregister() -> None:
    if bpy is None:
        return
    if hasattr(bpy.types.Scene, "nsgo_bridge"):
        del bpy.types.Scene.nsgo_bridge
    for cls in reversed(_CLASSES):
        bpy.utils.unregister_class(cls)
