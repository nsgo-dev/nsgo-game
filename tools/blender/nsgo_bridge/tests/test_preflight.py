"""Unit tests for nsgo_bridge.preflight (no Blender binary required)."""

from __future__ import annotations

import math
import os
import sys
import unittest

_BLENDER_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
if _BLENDER_DIR not in sys.path:
    sys.path.insert(0, _BLENDER_DIR)

from nsgo_bridge import bl_info
from nsgo_bridge.preflight import (
    build_collider_extras,
    build_collider_name,
    build_lod_name,
    build_msft_lod_metadata,
    build_socket_extras,
    build_socket_name,
    check_forward_convention,
    check_inverted_normals,
    check_metric_units,
    check_object_scale,
    check_vertex_weights,
    limit_and_normalize_weights,
    mesh_signed_volume,
    pose_markers_to_events,
    run_blender_preflight,
    sync_blender_pose_markers,
)


def _unit_cube_mesh(invert: bool = False):
    verts = [
        (0.0, 0.0, 0.0),
        (1.0, 0.0, 0.0),
        (1.0, 1.0, 0.0),
        (0.0, 1.0, 0.0),
        (0.0, 0.0, 1.0),
        (1.0, 0.0, 1.0),
        (1.0, 1.0, 1.0),
        (0.0, 1.0, 1.0),
    ]
    # Outward CCW faces.
    faces = [
        (0, 3, 2, 1),  # -Z
        (4, 5, 6, 7),  # +Z
        (0, 1, 5, 4),  # -Y
        (2, 3, 7, 6),  # +Y
        (0, 4, 7, 3),  # -X
        (1, 2, 6, 5),  # +X
    ]
    if invert:
        faces = [tuple(reversed(f)) for f in faces]
    return verts, faces


class TestPreflight(unittest.TestCase):
    def test_addon_metadata(self) -> None:
        self.assertEqual(bl_info["name"], "NSGo Bridge")
        self.assertGreaterEqual(bl_info["blender"], (4, 0, 0))

    def test_metric_units(self) -> None:
        self.assertEqual(check_metric_units("METRIC", 1.0), [])
        issues = check_metric_units("IMPERIAL", 0.01)
        codes = {i.code for i in issues}
        self.assertEqual(codes, {"UNIT_SYSTEM", "UNIT_SCALE"})
        self.assertTrue(all(i.severity == "error" and i.fixable for i in issues))

    def test_forward_convention(self) -> None:
        self.assertEqual(check_forward_convention("-Y", "+Z", export_yup=True), [])
        issues = check_forward_convention("+Y", "+Y", export_yup=False)
        self.assertEqual({i.code for i in issues}, {"FORWARD_AXIS", "UP_AXIS", "EXPORT_YUP"})

    def test_object_scale_checks(self) -> None:
        self.assertEqual(check_object_scale("Cube", (1.0, 1.0, 1.0)), [])
        neg = check_object_scale("Mirror", (-1.0, 1.0, 1.0))
        self.assertEqual(len(neg), 1)
        self.assertEqual(neg[0].code, "NEGATIVE_SCALE")
        self.assertEqual(neg[0].severity, "error")

        non_uniform = check_object_scale("Stretched", (1.0, 2.0, 1.0))
        self.assertEqual([i.code for i in non_uniform], ["NON_UNIFORM_SCALE"])

        uniform = check_object_scale("Scaled", (2.0, 2.0, 2.0))
        self.assertEqual([i.code for i in uniform], ["UNAPPLIED_SCALE"])

        nan_issue = check_object_scale("Broken", (math.nan, 1.0, 1.0))
        self.assertEqual([i.code for i in nan_issue], ["NON_FINITE_SCALE"])

    def test_inverted_normals_and_signed_volume(self) -> None:
        verts, outward = _unit_cube_mesh(invert=False)
        self.assertAlmostEqual(mesh_signed_volume(verts, outward), 1.0, places=5)
        self.assertEqual(check_inverted_normals("Crate", verts, outward), [])

        verts_inv, inward = _unit_cube_mesh(invert=True)
        self.assertAlmostEqual(mesh_signed_volume(verts_inv, inward), -1.0, places=5)
        issues = check_inverted_normals("InsideOut", verts_inv, inward)
        self.assertEqual([i.code for i in issues], ["INVERTED_WINDING"])

    def test_limit_total_4_and_normalize_all(self) -> None:
        # 6 influences including ties, zero, negative, and NaN.
        raw = [
            (5, 0.1),
            (2, 0.4),
            (0, 0.4),
            (3, 0.3),
            (1, 0.2),
            (4, 0.0),
            (6, -0.5),
            (7, math.nan),
        ]
        result = limit_and_normalize_weights(raw, max_influences=4)
        # Top 4 weights are 0.4 (group 0), 0.4 (group 2), 0.3 (group 3), 0.2 (group 1) -> sum 1.3.
        self.assertEqual([idx for idx, _ in result], [0, 2, 3, 1])
        self.assertAlmostEqual(sum(w for _, w in result), 1.0, places=6)
        self.assertAlmostEqual(result[0][1], 0.4 / 1.3, places=6)

        issues = check_vertex_weights("HeroMesh", [raw], max_influences=4)
        self.assertEqual({i.code for i in issues}, {"SKIN_INFLUENCES", "SKIN_UNNORMALIZED"})
        self.assertEqual(check_vertex_weights("HeroMesh", [result], max_influences=4), [])

    def test_pose_markers_to_events(self) -> None:
        markers = [
            (30.0, "wave_end"),
            (15.0, "wave_apex"),
            (0.0, "wave_start"),
            (15.0, "a_apex_first"),
            (10.0, "   "),
        ]
        events = pose_markers_to_events(markers, fps=30.0, start_frame=0.0)
        self.assertEqual(
            events,
            [
                {"time": 0.0, "name": "wave_start"},
                {"time": 0.5, "name": "a_apex_first"},
                {"time": 0.5, "name": "wave_apex"},
                {"time": 1.0, "name": "wave_end"},
            ],
        )
        with self.assertRaises(ValueError):
            pose_markers_to_events(markers, fps=0.0)

    def test_collider_lod_socket_builders(self) -> None:
        self.assertEqual(build_collider_name("Wall", "box", draw=False), "Wall-boxcolonly")
        self.assertEqual(build_collider_name("Wall-boxcolonly", "capsule", draw=False), "Wall-capsulecolonly")
        self.assertEqual(build_collider_name("Ramp", "convex", draw=True), "Ramp-convcol")

        col = build_collider_extras(
            "capsule",
            draw=False,
            trigger=True,
            tag="Limb",
            radius=0.2,
            height=0.8,
            friction=0.5,
            restitution=0.1,
            layer=2,
            mask=7,
        )
        self.assertEqual(col["shape"], "capsule")
        self.assertFalse(col["draw"])
        self.assertTrue(col["trigger"])
        self.assertEqual(col["radius"], 0.2)

        self.assertEqual(build_lod_name("Tree_LOD2", 0), "Tree_LOD0")
        ext, extras = build_msft_lod_metadata([1, 2], [0.5, 0.2, 0.05])
        self.assertEqual(ext, {"MSFT_lod": {"ids": [1, 2]}})
        self.assertEqual(extras, {"MSFT_screencoverage": [0.5, 0.2, 0.05]})

        self.assertEqual(build_socket_name("HandR", style="prefix"), "Socket_HandR")
        self.assertEqual(build_socket_name("Socket_Muzzle", style="suffix"), "Muzzle-socket")
        sock = build_socket_extras(
            "HandR",
            bone="Hand.R",
            tags=["weapon", "right_hand", "weapon", ""],
            offset=[0.0, 0.1, 0.0],
            rotation=[0.0, 0.0, 0.0, 2.0],
        )
        self.assertEqual(
            sock,
            {
                "name": "HandR",
                "bone": "Hand.R",
                "tags": ["right_hand", "weapon"],
                "offset": [0.0, 0.1, 0.0],
                "rotation": [0.0, 0.0, 0.0, 1.0],
            },
        )

    def test_mock_blender_preflight_and_pose_markers(self) -> None:
        class _Units:
            system = "IMPERIAL"
            scale_length = 0.01

        class _Render:
            fps = 30
            fps_base = 1.0

        class _Scene:
            unit_settings = _Units()
            render = _Render()

        class _Marker:
            def __init__(self, frame: float, name: str) -> None:
                self.frame = frame
                self.name = name

        class _Action(dict):
            def __init__(self) -> None:
                super().__init__()
                self.frame_range = (10.0, 40.0)
                self.pose_markers = [_Marker(25.0, "impact"), _Marker(10.0, "start")]

        scene = _Scene()
        action = _Action()
        report = run_blender_preflight(scene, [], [action], auto_fix=True)
        self.assertTrue(report.ok(strict=True))
        self.assertEqual(scene.unit_settings.system, "METRIC")
        self.assertEqual(scene.unit_settings.scale_length, 1.0)
        self.assertEqual(
            action["events"],
            [{"time": 0.0, "name": "start"}, {"time": 0.5, "name": "impact"}],
        )
        self.assertEqual(sync_blender_pose_markers(scene, [action]), 1)

    def test_concave_ngon_newell_normal_not_falsely_flagged(self) -> None:
        # Concave L-shaped polygon in XY plane with CCW winding (+Z normal),
        # where vertex 0 is the reflex corner so (v1-v0)x(v2-v0) points -Z,
        # while Newell's normal over the full polygon correctly points +Z.
        verts = [
            (1.0, 1.0, 0.0),  # 0: reflex corner
            (1.0, 2.0, 0.0),  # 1
            (0.0, 2.0, 0.0),  # 2
            (0.0, 0.0, 0.0),  # 3
            (2.0, 0.0, 0.0),  # 4
            (2.0, 1.0, 0.0),  # 5
        ]
        polys = [(0, 1, 2, 3, 4, 5)]
        normals = [(0.0, 0.0, 1.0)]
        self.assertEqual(check_inverted_normals("ConcaveNGon", verts, polys, normals), [])
        # Opposite normal must be flagged.
        issues = check_inverted_normals("ConcaveNGon", verts, polys, [(0.0, 0.0, -1.0)])
        self.assertEqual([i.code for i in issues], ["INVERTED_NORMALS"])

    def test_socket_extras_csv_mode_for_blender_idproperty(self) -> None:
        csv_sock = build_socket_extras(
            "HandR",
            bone="Hand.R",
            tags=["weapon", "right_hand", "weapon"],
            tags_as_csv=True,
        )
        self.assertEqual(csv_sock["tags"], "right_hand, weapon")

    def test_auto_fix_preserves_selection_active_mode_and_skips_zero_scale(self) -> None:
        transform_applied: list[str] = []

        class _Obj:
            def __init__(self, name: str, scale: tuple[float, float, float]) -> None:
                self.name = name
                self.type = "MESH"
                self.scale = list(scale)
                self.data = None
                self.vertex_groups = None
                self.selected = False
                self.mode = "OBJECT"

            def select_set(self, val: bool) -> None:
                self.selected = val

        obj_a = _Obj("MeshA", (2.0, 2.0, 2.0))
        obj_b = _Obj("MeshB", (1.0, 1.0, 1.0))
        obj_zero = _Obj("ZeroMesh", (0.0, 1.0, 1.0))
        obj_a.selected = True
        obj_b.selected = True
        obj_a.mode = "EDIT"
        all_objs = [obj_a, obj_b, obj_zero]

        class _Units:
            system = "METRIC"
            scale_length = 1.0

        class _Render:
            fps = 30
            fps_base = 1.0

        class _Scene:
            unit_settings = _Units()
            render = _Render()

        class _ViewLayerObjs:
            active = obj_a

        class _ViewLayer:
            objects = _ViewLayerObjs()

        class _Context:
            scene = _Scene()
            view_layer = _ViewLayer()
            mode = "EDIT"

            @property
            def selected_objects(self):
                return [o for o in all_objs if o.selected]

            @property
            def active_object(self):
                return self.view_layer.objects.active

        ctx = _Context()

        class _ObjOps:
            @staticmethod
            def select_all(action="DESELECT"):
                for o in all_objs:
                    o.selected = action == "SELECT"

            @staticmethod
            def mode_set(mode="OBJECT"):
                ctx.mode = mode
                if ctx.view_layer.objects.active is not None:
                    ctx.view_layer.objects.active.mode = mode

            @staticmethod
            def transform_apply(location=False, rotation=True, scale=True):
                act = ctx.view_layer.objects.active
                transform_applied.append(act.name)
                act.scale = [1.0, 1.0, 1.0]

        class _Ops:
            object = _ObjOps()

        class _MockBpy:
            context = ctx
            ops = _Ops()

        report = run_blender_preflight(
            ctx.scene,
            [obj_a, obj_b, obj_zero],
            auto_fix=True,
            bpy_module=_MockBpy(),
        )
        # Only fixable MeshA should have transform_apply called; ZERO_SCALE ZeroMesh must NOT be collapsed.
        self.assertEqual(transform_applied, ["MeshA"])
        self.assertEqual([i.code for i in report.errors], ["ZERO_SCALE"])
        # Original selection, active object, and mode must be restored.
        self.assertEqual([o.name for o in ctx.selected_objects], ["MeshA", "MeshB"])
        self.assertIs(ctx.view_layer.objects.active, obj_a)
        self.assertEqual(ctx.mode, "EDIT")


if __name__ == "__main__":
    unittest.main()
