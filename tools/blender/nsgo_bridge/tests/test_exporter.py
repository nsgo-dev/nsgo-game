"""Unit tests for nsgo_bridge.exporter, CLI argument parsing, zip packaging, and mock bpy export."""

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
import tomllib
import unittest
import zipfile

_BLENDER_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
if _BLENDER_DIR not in sys.path:
    sys.path.insert(0, _BLENDER_DIR)

from nsgo_bridge.exporter import (
    ExportConfig,
    build_addon_zip,
    build_gltf_export_kwargs,
    export_scene,
    parse_cli_args,
    run_game_check,
)


class TestExporter(unittest.TestCase):
    def test_parse_cli_args_after_double_dash(self) -> None:
        ns = parse_cli_args(
            [
                "blender",
                "--background",
                "art/hero.blend",
                "--python",
                "tools/blender/export_glb.py",
                "--",
                "--output",
                "resources/models/hero.glb",
                "--material-yaml",
                "--import-yaml",
                "--strict",
                "--game-check",
                ".",
            ]
        )
        self.assertEqual(ns.output, "resources/models/hero.glb")
        self.assertTrue(ns.material_yaml)
        self.assertTrue(ns.import_yaml)
        self.assertTrue(ns.strict)
        self.assertEqual(ns.game_check, ".")

    def test_gltf_export_kwargs_enforce_nsgo_contract(self) -> None:
        kw = build_gltf_export_kwargs("/tmp/out.glb", selected_only=True, draco=False)
        self.assertEqual(kw["export_format"], "GLB")
        self.assertTrue(kw["export_yup"])
        self.assertTrue(kw["export_apply"])
        self.assertTrue(kw["export_extras"])
        self.assertFalse(kw["export_all_influences"])
        self.assertTrue(kw["use_selection"])
        self.assertFalse(kw["export_draco_mesh_compression_enable"])

    def test_blender_manifest_toml_valid(self) -> None:
        manifest_path = os.path.join(_BLENDER_DIR, "nsgo_bridge", "blender_manifest.toml")
        with open(manifest_path, "rb") as fh:
            data = tomllib.load(fh)
        self.assertEqual(data["id"], "nsgo_bridge")
        self.assertEqual(data["type"], "add-on")
        self.assertEqual(data["blender_version_min"], "4.2.0")
        self.assertNotIn("Pipeline", data["tags"])
        self.assertIn("3D View", data["tags"])

    def test_build_addon_zip_deterministic_and_installable(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            z1 = os.path.join(tmp, "a.zip")
            z2 = os.path.join(tmp, "b.zip")
            z_legacy = os.path.join(tmp, "legacy.zip")
            build_addon_zip(z1)
            build_addon_zip(z2)
            build_addon_zip(z_legacy, legacy=True)
            with open(z1, "rb") as f1, open(z2, "rb") as f2:
                self.assertEqual(f1.read(), f2.read())
            # Default Blender 4.2+ Extension archive puts manifest and modules at ZIP root.
            with zipfile.ZipFile(z1, "r") as zf:
                names = set(zf.namelist())
                self.assertIn("__init__.py", names)
                self.assertIn("blender_manifest.toml", names)
                self.assertIn("preflight.py", names)
                self.assertIn("material_yaml.py", names)
                self.assertIn("exporter.py", names)
                self.assertIn("panels.py", names)
                self.assertFalse(any("tests/" in n for n in names))
            # Legacy Blender 4.0-4.1 archive nests under nsgo_bridge/.
            with zipfile.ZipFile(z_legacy, "r") as zf:
                names = set(zf.namelist())
                self.assertIn("nsgo_bridge/__init__.py", names)
                self.assertIn("nsgo_bridge/blender_manifest.toml", names)

    def test_run_game_check_injectable_runner(self) -> None:
        calls: list[tuple[list[str], str]] = []

        def fake_run(cmd, cwd=None, capture_output=True, text=True, check=False):
            calls.append((list(cmd), str(cwd)))
            return subprocess.CompletedProcess(cmd, 0, stdout="ok\n", stderr="")

        rc, out = run_game_check("/proj", game_bin="game", runner=fake_run)
        self.assertEqual(rc, 0)
        self.assertEqual(out, "ok")
        self.assertEqual(calls, [(["game", "check"], "/proj")])

    def test_export_scene_pipeline_with_mock_bpy(self) -> None:
        exported_kwargs: list[dict] = []

        class _Units:
            system = "METRIC"
            scale_length = 1.0

        class _Render:
            fps = 30
            fps_base = 1.0

        class _Scene:
            unit_settings = _Units()
            render = _Render()

        class _Mat:
            name = "CrateMat"
            users = 1
            use_nodes = False
            use_backface_culling = True
            blend_method = "OPAQUE"
            diffuse_color = (0.7, 0.5, 0.3, 1.0)
            metallic = 0.1
            roughness = 0.8

        class _Data:
            objects = []
            actions = []
            materials = [_Mat()]

        class _ExportSceneOps:
            @staticmethod
            def gltf(**kwargs):
                exported_kwargs.append(kwargs)
                with open(kwargs["filepath"], "wb") as fh:
                    fh.write(b"glTF")

        class _Ops:
            export_scene = _ExportSceneOps()

        class _Context:
            scene = _Scene()
            selected_objects = []

        class _MockBpy:
            context = _Context()
            data = _Data()
            ops = _Ops()

        with tempfile.TemporaryDirectory() as tmp:
            res_dir = os.path.join(tmp, "resources")
            out_glb = os.path.join(res_dir, "models", "crate.glb")
            check_calls: list[list[str]] = []

            def fake_check(cmd, cwd=None, capture_output=True, text=True, check=False):
                check_calls.append(list(cmd))
                return subprocess.CompletedProcess(cmd, 0, stdout="all checks passed\n", stderr="")

            cfg = ExportConfig(
                output=out_glb,
                material_yaml=True,
                import_yaml=True,
                resource_root=res_dir,
                game_check=tmp,
            )
            res = export_scene(cfg, bpy_module=_MockBpy(), check_runner=fake_check)
            self.assertEqual(len(exported_kwargs), 1)
            self.assertEqual(exported_kwargs[0]["filepath"], os.path.abspath(out_glb))
            self.assertTrue(os.path.isfile(res.output_glb))
            self.assertIn("CrateMat", res.material_files)
            self.assertTrue(os.path.isfile(res.import_file))
            self.assertEqual(res.game_check_returncode, 0)
            self.assertEqual(check_calls, [["game", "check"]])

    def test_selected_only_emits_only_selected_materials_and_rejects_bad_scale(self) -> None:
        class _Units:
            system = "METRIC"
            scale_length = 1.0

        class _Render:
            fps = 30
            fps_base = 1.0

        class _Scene:
            unit_settings = _Units()
            render = _Render()

        class _Mat:
            def __init__(self, name: str) -> None:
                self.name = name
                self.users = 1
                self.use_nodes = False
                self.use_backface_culling = True
                self.blend_method = "OPAQUE"
                self.diffuse_color = (0.5, 0.5, 0.5, 1.0)
                self.metallic = 0.0
                self.roughness = 0.5

        mat_sel = _Mat("SelectedMat")
        mat_other = _Mat("UnselectedMat")

        class _Slot:
            def __init__(self, mat) -> None:
                self.material = mat

        class _Obj:
            def __init__(self, name: str, mat) -> None:
                self.name = name
                self.type = "MESH"
                self.scale = (1.0, 1.0, 1.0)
                self.data = None
                self.vertex_groups = None
                self.material_slots = [_Slot(mat)]

        obj_sel = _Obj("SelMesh", mat_sel)
        obj_other = _Obj("OtherMesh", mat_other)

        class _ExportSceneOps:
            @staticmethod
            def gltf(**kwargs):
                with open(kwargs["filepath"], "wb") as fh:
                    fh.write(b"glTF")

        class _Ops:
            export_scene = _ExportSceneOps()

        class _Data:
            objects = [obj_sel, obj_other]
            actions = []
            materials = [mat_sel, mat_other]

        class _Context:
            scene = _Scene()
            selected_objects = [obj_sel]

        class _MockBpy:
            context = _Context()
            data = _Data()
            ops = _Ops()

        with tempfile.TemporaryDirectory() as tmp:
            out_glb = os.path.join(tmp, "resources", "models", "sel.glb")
            cfg = ExportConfig(
                output=out_glb,
                material_yaml=True,
                selected_only=True,
                auto_fix=False,
                resource_root=os.path.join(tmp, "resources"),
            )
            res = export_scene(cfg, bpy_module=_MockBpy())
            self.assertEqual(list(res.material_files.keys()), ["SelectedMat"])

            with self.assertRaises(ValueError):
                export_scene(ExportConfig(output=out_glb, scale=0.0), bpy_module=_MockBpy())
            with self.assertRaises(ValueError):
                export_scene(ExportConfig(output=out_glb, scale=-1.0), bpy_module=_MockBpy())


if __name__ == "__main__":
    unittest.main()
