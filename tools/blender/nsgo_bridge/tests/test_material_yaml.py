"""Unit tests for nsgo_bridge.material_yaml (.material.yaml & .import.yaml)."""

from __future__ import annotations

import os
import sys
import tempfile
import unittest

_BLENDER_DIR = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
if _BLENDER_DIR not in sys.path:
    sys.path.insert(0, _BLENDER_DIR)

from nsgo_bridge.material_yaml import (
    IMPORT_SCHEMA_COMMENT,
    MATERIAL_SCHEMA_COMMENT,
    ImportSidecarSpec,
    MaterialSpec,
    ModelLODSpec,
    linear_rgba_to_css,
    material_filename,
    render_import_yaml,
    render_material_yaml,
    sanitize_relative_path,
    write_material_sidecars,
)


class TestMaterialYAML(unittest.TestCase):
    def test_render_material_yaml_deterministic(self) -> None:
        spec = MaterialSpec(
            name="Hero Armor",
            base_color=(0.5, 0.25, 0.1, 1.0),
            metallic=0.85,
            roughness=0.25,
            emissive=(0.2, 0.6, 1.0),
            emissive_strength=2.5,
            normal_scale=1.2,
            alpha_mode="MASK",
            alpha_cutoff=0.4,
            double_sided=True,
            textures={
                "normal": "textures\\hero_normal.png",
                "baseColor": "//textures/hero_albedo.png",
                "metallicRoughness": "textures/hero_orm.png",
            },
        )
        out1 = render_material_yaml(spec)
        out2 = render_material_yaml(spec)
        self.assertEqual(out1, out2)

        lines = out1.splitlines()
        self.assertEqual(lines[0], MATERIAL_SCHEMA_COMMENT)
        self.assertEqual(lines[1], "version: 1")
        self.assertIn("name: Hero Armor", lines)
        self.assertIn("blend: opaque", lines)
        self.assertIn("cull: none", lines)
        self.assertIn("frontFace: ccw", lines)
        self.assertIn("  alphaCutoff: 0.4", lines)
        self.assertIn("  emissiveStrength: 2.5", lines)
        self.assertIn("  metallic: 0.85", lines)
        self.assertIn("  normalScale: 1.2", lines)
        self.assertIn("  roughness: 0.25", lines)
        self.assertIn("  baseColor: textures/hero_albedo.png", lines)
        self.assertIn("  normal: textures/hero_normal.png", lines)
        # Keys under scalars must be sorted alphabetically.
        scalar_idx = lines.index("scalars:")
        scalar_keys = [l.strip().split(":")[0] for l in lines[scalar_idx + 1 : scalar_idx + 6]]
        self.assertEqual(scalar_keys, sorted(scalar_keys))

    def test_blend_mode_sets_alpha_and_depth_write_false(self) -> None:
        spec = MaterialSpec(
            name="Glass",
            base_color=(1.0, 1.0, 1.0, 0.5),
            alpha_mode="BLEND",
        )
        out = render_material_yaml(spec)
        self.assertIn("blend: alpha\n", out)
        self.assertIn("depthWrite: false\n", out)
        self.assertIn('baseColor: "rgba(255, 255, 255, 0.5)"', out)

    def test_sanitize_relative_path_rejects_escape(self) -> None:
        self.assertEqual(sanitize_relative_path("textures\\a\\b.png"), "textures/a/b.png")
        with self.assertRaises(ValueError):
            sanitize_relative_path("../outside.png")
        with self.assertRaises(ValueError):
            sanitize_relative_path("/abs/path.png")
        with tempfile.TemporaryDirectory() as tmp:
            res = os.path.join(tmp, "resources")
            os.makedirs(os.path.join(res, "textures"))
            tex = os.path.join(res, "textures", "stone.png")
            self.assertEqual(sanitize_relative_path(tex, resource_root=res), "textures/stone.png")
            with self.assertRaises(ValueError):
                sanitize_relative_path(os.path.join(tmp, "art", "raw.png"), resource_root=res)

    def test_write_material_sidecars_handles_slug_collisions(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            res = os.path.join(tmp, "resources")
            out_dir = os.path.join(res, "materials")
            specs = [
                MaterialSpec(name="Metal A"),
                MaterialSpec(name="Metal.A"),
            ]
            written = write_material_sidecars(specs, out_dir, resource_root=res)
            self.assertEqual(len(written), 2)
            self.assertEqual(len(set(written.values())), 2)
            for rel in written.values():
                self.assertTrue(os.path.isfile(os.path.join(res, rel)))

    def test_render_import_yaml(self) -> None:
        spec = ImportSidecarSpec(
            scale=1.0,
            animations=True,
            fps=30.0,
            lod_hysteresis=0.05,
            lods=[
                ModelLODSpec(node="Tree_LOD0", min_screen_ratio=0.5),
                ModelLODSpec(node="Tree_LOD1", min_screen_ratio=0.15),
            ],
            materials={"Hero Armor": "materials/hero_armor.material.yaml"},
            skip_nodes=["HelperRig"],
        )
        out = render_import_yaml(spec)
        self.assertTrue(out.startswith(IMPORT_SCHEMA_COMMENT + "\nversion: 1\nmodel:\n"))
        self.assertIn("  animations: true\n", out)
        self.assertIn("  lodHysteresis: 0.05\n", out)
        self.assertIn("  fps: 30\n", out)
        self.assertIn("    Hero Armor: materials/hero_armor.material.yaml\n", out)
        self.assertIn("    - HelperRig\n", out)

    def test_color_and_filename_helpers(self) -> None:
        self.assertEqual(linear_rgba_to_css((1.0, 0.0, 0.0, 1.0)), "#ff0000")
        self.assertEqual(material_filename("My Hero.001"), "my_hero_001.material.yaml")

    def test_yaml_special_chars_and_control_chars_quoted(self) -> None:
        from nsgo_bridge.material_yaml import _yaml_scalar_str

        for special in ("Armor:", "Helper:", "...", "---", ".inf", "+.inf", "-.inf", ".nan", "0x10", "0o77", "0b101", "1_000", "a\u2028b", "a\x07b"):
            rendered = _yaml_scalar_str(special)
            self.assertTrue(rendered.startswith('"') and rendered.endswith('"'), f"{special!r} -> {rendered!r}")
        self.assertEqual(_yaml_scalar_str("a\u2028b"), '"a\\Lb"')
        self.assertEqual(_yaml_scalar_str("a\u2029b"), '"a\\Pb"')
        self.assertEqual(_yaml_scalar_str("a\x07b"), '"a\\x07b"')

    def test_extract_blender_42_surface_render_method_and_separate_mr_warning(self) -> None:
        from nsgo_bridge.material_yaml import extract_principled_material

        class _Img:
            def __init__(self, path: str) -> None:
                self.filepath_raw = path

        class _TexNode:
            type = "TEX_IMAGE"

            def __init__(self, path: str) -> None:
                self.image = _Img(path)

        class _Link:
            def __init__(self, node) -> None:
                self.from_node = node

        class _Socket:
            def __init__(self, default_value, tex_path: str = "") -> None:
                self.default_value = default_value
                self.is_linked = bool(tex_path)
                self.links = [_Link(_TexNode(tex_path))] if tex_path else []

        class _BSDF:
            type = "BSDF_PRINCIPLED"
            inputs = {
                "Base Color": _Socket((1.0, 1.0, 1.0, 1.0)),
                "Alpha": _Socket(1.0),
                "Metallic": _Socket(0.5, "textures/metal.png"),
                "Roughness": _Socket(0.5, "textures/rough.png"),
            }

        class _Tree:
            nodes = [_BSDF()]

        class _Mat42:
            name = "Glass42"
            use_nodes = True
            node_tree = _Tree()
            use_backface_culling = True
            surface_render_method = "BLENDED"
            blend_method = "OPAQUE"

        spec = extract_principled_material(_Mat42())
        self.assertEqual(spec.alpha_mode, "BLEND")
        self.assertEqual(len(spec.warnings), 1)
        self.assertIn("ORM", spec.warnings[0])


if __name__ == "__main__":
    unittest.main()
