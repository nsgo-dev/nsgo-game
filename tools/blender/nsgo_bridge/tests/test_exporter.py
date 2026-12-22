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
        self.assertEqual(data["blender_version_min"], "4.0.0")

    def test_build_addon_zip_deterministic_and_installable(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            z1 = os.path.join(tmp, "a.zip")
            z2 = os.path.join(tmp, "b.zip")
            build_addon_zip(z1)
            build_addon_zip(z2)
            with open(z1, "rb") as f1, open(z2, "rb") as f2:
                self.assertEqual(f1.read(), f2.read())
            with zipfile.ZipFile(z1, "r") as zf:
                names = set(zf.namelist())
                self.assertIn("nsgo_bridge/__init__.py", names)
                self.assertIn("nsgo_bridge/blender_manifest.toml", names)
                self.assertIn("nsgo_bridge/preflight.py", names)
                self.assertIn("nsgo_bridge/material_yaml.py", names)
                self.assertIn("nsgo_bridge/exporter.py", names)
                self.assertIn("nsgo_bridge/panels.py", names)
                self.assertFalse(any("tests/" in n for n in names))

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


if __name__ == "__main__":
    unittest.main()
