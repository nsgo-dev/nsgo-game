"""Deterministic ``.material.yaml`` and ``.import.yaml`` sidecar generators for NSGo Game.

Output conforms strictly to:
- ``pkg/tooling/hotreload/material.go`` (``MaterialDef``, version 1, ``KnownFields(true)``)
- ``pkg/importsettings/importsettings.go`` (``File``, version 1, ``KnownFields(true)``)

Implemented in pure Python with zero third-party dependencies so it runs identically
inside Blender's embedded Python and plain CPython 3.11+ unit tests.
"""

from __future__ import annotations

from dataclasses import dataclass, field
import math
import os
import posixpath
from typing import Any, Mapping, Sequence

MATERIAL_SCHEMA_COMMENT = "# yaml-language-server: $schema=https://nsgo.games/schemas/material.v1.json"
IMPORT_SCHEMA_COMMENT = "# yaml-language-server: $schema=https://nsgo.games/schemas/import.v1.json"

VALID_BLENDS = frozenset({"opaque", "alpha", "premultiplied", "additive", "multiply"})
VALID_CULLS = frozenset({"none", "front", "back"})
VALID_FRONT_FACES = frozenset({"ccw", "cw"})
VALID_DEPTH_COMPARES = frozenset(
    {"never", "less", "equal", "lessEqual", "greater", "notEqual", "greaterEqual", "always"}
)

_YAML_KEYWORDS = frozenset(
    {
        "true",
        "false",
        "null",
        "yes",
        "no",
        "on",
        "off",
        "~",
        ".inf",
        "+.inf",
        "-.inf",
        ".nan",
        "+.nan",
        "-.nan",
    }
)


@dataclass
class MaterialSpec:
    """PBR material parameters extracted from Blender or constructed in tests."""

    name: str
    base_color: tuple[float, float, float, float] = (1.0, 1.0, 1.0, 1.0)
    metallic: float = 0.0
    roughness: float = 0.5
    emissive: tuple[float, float, float] = (0.0, 0.0, 0.0)
    emissive_strength: float = 1.0
    normal_scale: float = 1.0
    alpha_mode: str = "OPAQUE"  # "OPAQUE", "MASK", "BLEND"
    alpha_cutoff: float = 0.5
    double_sided: bool = False
    ior: float = 1.5
    shader: str = ""
    textures: dict[str, str] = field(default_factory=dict)
    extra_scalars: dict[str, float] = field(default_factory=dict)
    extra_vec2: dict[str, tuple[float, float]] = field(default_factory=dict)
    extra_vec3: dict[str, tuple[float, float, float]] = field(default_factory=dict)
    extra_vec4: dict[str, tuple[float, float, float, float]] = field(default_factory=dict)
    warnings: list[str] = field(default_factory=list)


@dataclass
class ModelLODSpec:
    """Single LOD entry matching ``importsettings.ModelLOD``."""

    node: str = ""
    mesh: str = ""
    min_screen_ratio: float = 0.0
    max_distance: float = 0.0


@dataclass
class ImportSidecarSpec:
    """Model ``.import.yaml`` sidecar matching ``pkg/importsettings/importsettings.go``."""

    scale: float = 0.0
    animations: bool | None = True
    texture_format: str = ""
    fps: float = 0.0
    lod_hysteresis: float = 0.0
    lods: list[ModelLODSpec] = field(default_factory=list)
    materials: dict[str, str] = field(default_factory=dict)
    skip_nodes: list[str] = field(default_factory=list)


def _clamp01(v: float) -> float:
    f = float(v)
    if not math.isfinite(f):
        return 0.0
    return max(0.0, min(1.0, f))


def _finite(v: float, name: str) -> float:
    f = float(v)
    if not math.isfinite(f):
        raise ValueError(f"{name} must be finite, got {v!r}")
    if f == 0.0:
        return 0.0
    return f


def _fmt_float(v: float) -> str:
    f = _finite(v, "number")
    rounded = round(f, 6)
    if rounded == 0.0:
        return "0"
    if rounded == int(rounded) and abs(rounded) < 1e9:
        return str(int(rounded))
    text = f"{rounded:.6f}".rstrip("0").rstrip(".")
    return text if text != "-0" else "0"


def _looks_like_yaml_number(value: str) -> bool:
    """Return True when YAML 1.1/1.2 parsers may interpret value as an int or float."""
    stripped = value.replace("_", "")
    if not stripped:
        return False
    try:
        float(stripped)
        return True
    except ValueError:
        pass
    low = stripped.lower()
    if low.startswith(("+", "-")):
        low = low[1:]
    for prefix, base in (("0x", 16), ("0o", 8), ("0b", 2)):
        if low.startswith(prefix) and len(low) > 2:
            try:
                int(low[2:], base)
                return True
            except ValueError:
                return False
    return False


def _yaml_escape_double_quoted(value: str) -> str:
    """Escape a string safely for YAML 1.2 double-quoted scalars."""
    out: list[str] = []
    for ch in value:
        code = ord(ch)
        if ch == "\\":
            out.append("\\\\")
        elif ch == '"':
            out.append('\\"')
        elif ch == "\n":
            out.append("\\n")
        elif ch == "\r":
            out.append("\\r")
        elif ch == "\t":
            out.append("\\t")
        elif ch == "\x85":
            out.append("\\N")
        elif ch == "\u2028":
            out.append("\\L")
        elif ch == "\u2029":
            out.append("\\P")
        elif code < 0x20 or code == 0x7F:
            out.append(f"\\x{code:02x}")
        else:
            out.append(ch)
    return '"' + "".join(out) + '"'


def _yaml_scalar_str(value: str) -> str:
    """Format a YAML scalar string safely and deterministically."""
    if value == "":
        return '""'
    lower = value.lower()
    has_special_char = (
        ":" in value
        or "#" in value
        or any(
            ord(ch) < 0x20 or ord(ch) == 0x7F or ch in ("\x85", "\u2028", "\u2029", '"', "'", "\\")
            for ch in value
        )
    )
    needs_quote = (
        lower in _YAML_KEYWORDS
        or value in ("...", "---")
        or has_special_char
        or value[0] in ("#", "-", "?", ":", ",", "[", "]", "{", "}", "&", "*", "!", "|", ">", "'", '"', "%", "@", "`", " ")
        or value[-1] == " "
        or _looks_like_yaml_number(value)
    )
    if not needs_quote:
        return value
    return _yaml_escape_double_quoted(value)


def _linear_to_srgb_byte(c: float) -> int:
    lin = _clamp01(c)
    if lin <= 0.0031308:
        srgb = 12.92 * lin
    else:
        srgb = 1.055 * (lin ** (1.0 / 2.4)) - 0.055
    return max(0, min(255, int(round(_clamp01(srgb) * 255.0))))


def linear_rgba_to_css(rgba: Sequence[float]) -> str:
    """Convert linear RGBA [0..1] to a CSS color accepted by ``core.ParseColor``."""
    r = _linear_to_srgb_byte(rgba[0])
    g = _linear_to_srgb_byte(rgba[1])
    b = _linear_to_srgb_byte(rgba[2])
    a = _clamp01(rgba[3] if len(rgba) > 3 else 1.0)
    if a >= 0.999:
        return f"#{r:02x}{g:02x}{b:02x}"
    return f"rgba({r}, {g}, {b}, {_fmt_float(round(a, 4))})"


def linear_rgb_to_hex(rgb: Sequence[float]) -> str:
    """Convert linear RGB [0..1] to a ``#rrggbb`` hex color."""
    r = _linear_to_srgb_byte(rgb[0])
    g = _linear_to_srgb_byte(rgb[1])
    b = _linear_to_srgb_byte(rgb[2])
    return f"#{r:02x}{g:02x}{b:02x}"


def sanitize_relative_path(raw_path: str, resource_root: str | None = None) -> str:
    """Normalize a texture/material/shader path to a valid slash-separated fs.FS relative path.

    Raises ``ValueError`` if the path escapes ``resource_root`` or cannot be made
    a valid relative path (no leading ``/``, no ``..``, no backslashes).
    """
    if not raw_path or not raw_path.strip():
        raise ValueError("path must not be empty")
    text = raw_path.strip()
    # Blender relative paths start with "//".
    if text.startswith("//"):
        text = text[2:]
    if resource_root:
        abs_root = os.path.abspath(resource_root)
        candidate = text if os.path.isabs(text) else os.path.abspath(os.path.join(abs_root, text))
        try:
            rel = os.path.relpath(candidate, abs_root)
        except ValueError as exc:
            raise ValueError(f"path {raw_path!r} cannot be relativized against {resource_root!r}") from exc
        slash = rel.replace("\\", "/")
    else:
        slash = text.replace("\\", "/")
        if slash.startswith("/") or (len(slash) >= 2 and slash[1] == ":"):
            raise ValueError(f"path {raw_path!r} must be relative when resource_root is omitted")

    cleaned = posixpath.normpath(slash)
    if cleaned in (".", "..", "") or cleaned.startswith("../") or cleaned.startswith("/"):
        raise ValueError(f"path {raw_path!r} escapes resource root ({cleaned!r})")
    return cleaned


def material_filename(material_name: str) -> str:
    """Derive a deterministic, filesystem-safe ``<slug>.material.yaml`` filename."""
    cleaned = []
    for ch in material_name.strip().lower():
        if ch.isalnum() or ch in ("-", "_"):
            cleaned.append(ch)
        elif ch in (" ", ".", "/"):
            cleaned.append("_")
    slug = "".join(cleaned).strip("_")
    while "__" in slug:
        slug = slug.replace("__", "_")
    if not slug:
        slug = "material"
    return f"{slug}.material.yaml"


def render_material_yaml(spec: MaterialSpec, resource_root: str | None = None) -> str:
    """Render ``spec`` as deterministic 2-space YAML accepted by ``hotreload.ParseMaterial``.

    Top-level keys strictly follow ``hotreload.MaterialDef`` field order with zero
    unknown keys, sorted parameter maps, and the version-1 schema comment header.
    """
    alpha_mode = spec.alpha_mode.strip().upper() or "OPAQUE"
    if alpha_mode == "BLEND":
        blend = "alpha"
        depth_write: bool | None = False
    elif alpha_mode in ("OPAQUE", "MASK"):
        blend = "opaque"
        depth_write = None
    else:
        raise ValueError(f"unsupported alpha_mode {spec.alpha_mode!r}; expected OPAQUE, MASK, or BLEND")

    cull = "none" if spec.double_sided else "back"

    scalars: dict[str, float] = {
        "metallic": _clamp01(spec.metallic),
        "roughness": _clamp01(spec.roughness),
    }
    if alpha_mode == "MASK":
        scalars["alphaCutoff"] = _clamp01(spec.alpha_cutoff)
    if spec.normal_scale != 1.0 or "normal" in spec.textures:
        scalars["normalScale"] = _finite(spec.normal_scale, "normal_scale")
    em = tuple(_finite(v, "emissive") for v in spec.emissive)
    has_emissive = any(v > 0.0 for v in em)
    if has_emissive or spec.emissive_strength != 1.0:
        scalars["emissiveStrength"] = max(0.0, _finite(spec.emissive_strength, "emissive_strength"))
    if abs(_finite(spec.ior, "ior") - 1.5) > 1e-6:
        scalars["ior"] = _finite(spec.ior, "ior")
    for k, v in spec.extra_scalars.items():
        key = k.strip()
        if not key:
            raise ValueError("empty scalar key")
        scalars[key] = _finite(v, f"scalars.{key}")

    vec2_map: dict[str, tuple[float, float]] = {}
    for k, v in spec.extra_vec2.items():
        key = k.strip()
        if not key or len(v) != 2:
            raise ValueError(f"invalid vec2 entry {k!r}")
        vec2_map[key] = (_finite(v[0], key), _finite(v[1], key))

    vec3_map: dict[str, tuple[float, float, float]] = {}
    if has_emissive:
        vec3_map["emissive"] = (em[0], em[1], em[2])
    for k, v in spec.extra_vec3.items():
        key = k.strip()
        if not key or len(v) != 3:
            raise ValueError(f"invalid vec3 entry {k!r}")
        vec3_map[key] = (_finite(v[0], key), _finite(v[1], key), _finite(v[2], key))

    bc = tuple(_clamp01(v) for v in spec.base_color)
    vec4_map: dict[str, tuple[float, float, float, float]] = {
        "baseColorFactor": (bc[0], bc[1], bc[2], bc[3]),
    }
    for k, v in spec.extra_vec4.items():
        key = k.strip()
        if not key or len(v) != 4:
            raise ValueError(f"invalid vec4 entry {k!r}")
        vec4_map[key] = (_finite(v[0], key), _finite(v[1], key), _finite(v[2], key), _finite(v[3], key))

    colors: dict[str, str] = {
        "baseColor": linear_rgba_to_css(bc),
    }
    if has_emissive:
        colors["emissive"] = linear_rgb_to_hex(em)

    textures: dict[str, str] = {}
    for slot, raw_tex in spec.textures.items():
        slot_key = slot.strip()
        if not slot_key:
            raise ValueError("empty texture slot name")
        if not raw_tex or not raw_tex.strip():
            continue
        textures[slot_key] = sanitize_relative_path(raw_tex, resource_root=resource_root)

    lines: list[str] = [
        MATERIAL_SCHEMA_COMMENT,
        "version: 1",
    ]
    if spec.name.strip():
        lines.append(f"name: {_yaml_scalar_str(spec.name.strip())}")
    if spec.shader.strip():
        shader_rel = sanitize_relative_path(spec.shader.strip(), resource_root=resource_root)
        if not (shader_rel.lower().endswith(".wgsl") or shader_rel.lower().endswith(".kage")):
            raise ValueError(f"shader path {shader_rel!r} must end with .wgsl or .kage")
        lines.append(f"shader: {_yaml_scalar_str(shader_rel)}")
    lines.append(f"blend: {blend}")
    lines.append(f"cull: {cull}")
    lines.append("frontFace: ccw")
    if depth_write is not None:
        lines.append(f"depthWrite: {'true' if depth_write else 'false'}")

    if scalars:
        lines.append("scalars:")
        for key in sorted(scalars):
            lines.append(f"  {_yaml_scalar_str(key)}: {_fmt_float(scalars[key])}")
    if vec2_map:
        lines.append("vec2:")
        for key in sorted(vec2_map):
            x, y = vec2_map[key]
            lines.append(f"  {_yaml_scalar_str(key)}: [{_fmt_float(x)}, {_fmt_float(y)}]")
    if vec3_map:
        lines.append("vec3:")
        for key in sorted(vec3_map):
            x, y, z = vec3_map[key]
            lines.append(f"  {_yaml_scalar_str(key)}: [{_fmt_float(x)}, {_fmt_float(y)}, {_fmt_float(z)}]")
    if vec4_map:
        lines.append("vec4:")
        for key in sorted(vec4_map):
            x, y, z, w = vec4_map[key]
            lines.append(
                f"  {_yaml_scalar_str(key)}: [{_fmt_float(x)}, {_fmt_float(y)}, {_fmt_float(z)}, {_fmt_float(w)}]"
            )
    if colors:
        lines.append("colors:")
        for key in sorted(colors):
            lines.append(f"  {_yaml_scalar_str(key)}: {_yaml_escape_double_quoted(colors[key])}")
    if textures:
        lines.append("textures:")
        for key in sorted(textures):
            lines.append(f"  {_yaml_scalar_str(key)}: {_yaml_scalar_str(textures[key])}")

    return "\n".join(lines) + "\n"


def render_import_yaml(spec: ImportSidecarSpec, resource_root: str | None = None) -> str:
    """Render ``spec`` as deterministic 2-space YAML accepted by ``importsettings.Parse``."""
    model_lines: list[str] = []
    if spec.scale > 0.0:
        model_lines.append(f"  scale: {_fmt_float(spec.scale)}")
    if spec.animations is not None:
        model_lines.append(f"  animations: {'true' if spec.animations else 'false'}")
    if spec.texture_format.strip():
        tf = spec.texture_format.strip()
        if tf != "uastc":
            raise ValueError(f"unsupported textureFormat {tf!r}; expected 'uastc'")
        model_lines.append(f"  textureFormat: {tf}")
    if spec.lods:
        model_lines.append("  lods:")
        for lod in spec.lods:
            entry_fields: list[str] = []
            if lod.node.strip():
                entry_fields.append(f"node: {_yaml_scalar_str(lod.node.strip())}")
            elif lod.mesh.strip():
                entry_fields.append(f"mesh: {_yaml_scalar_str(lod.mesh.strip())}")
            if lod.min_screen_ratio > 0.0:
                entry_fields.append(f"minScreenRatio: {_fmt_float(lod.min_screen_ratio)}")
            if lod.max_distance > 0.0:
                entry_fields.append(f"maxDistance: {_fmt_float(lod.max_distance)}")
            if not entry_fields:
                entry_fields.append("minScreenRatio: 0")
            model_lines.append(f"    - {entry_fields[0]}")
            for extra in entry_fields[1:]:
                model_lines.append(f"      {extra}")
    if spec.lod_hysteresis > 0.0:
        if spec.lod_hysteresis > 0.5:
            raise ValueError(f"lodHysteresis must be in [0, 0.5], got {spec.lod_hysteresis}")
        model_lines.append(f"  lodHysteresis: {_fmt_float(spec.lod_hysteresis)}")
    if spec.fps > 0.0:
        model_lines.append(f"  fps: {_fmt_float(spec.fps)}")
    if spec.materials:
        model_lines.append("  materials:")
        for mat_name in sorted(spec.materials):
            clean_mat = mat_name.strip()
            if not clean_mat:
                continue
            rel = sanitize_relative_path(spec.materials[mat_name], resource_root=resource_root)
            model_lines.append(f"    {_yaml_scalar_str(clean_mat)}: {_yaml_scalar_str(rel)}")
    if spec.skip_nodes:
        deduped = sorted({n.strip() for n in spec.skip_nodes if n.strip()})
        if deduped:
            model_lines.append("  skipNodes:")
            for node_name in deduped:
                model_lines.append(f"    - {_yaml_scalar_str(node_name)}")

    if not model_lines:
        model_lines.append("  animations: true")

    lines = [
        IMPORT_SCHEMA_COMMENT,
        "version: 1",
        "model:",
        *model_lines,
    ]
    return "\n".join(lines) + "\n"


def _find_linked_image_path(socket: Any, bpy_module: Any = None) -> str:
    """Walk upstream from a Blender node input socket to find a linked Image Texture filepath."""
    if socket is None or not getattr(socket, "is_linked", False):
        return ""
    links = getattr(socket, "links", ())
    if not links:
        return ""
    node = getattr(links[0], "from_node", None)
    visited: set[int] = set()
    while node is not None and id(node) not in visited:
        visited.add(id(node))
        if getattr(node, "type", "") == "TEX_IMAGE":
            img = getattr(node, "image", None)
            if img is not None:
                raw = getattr(img, "filepath_raw", "") or getattr(img, "filepath", "")
                if raw and bpy_module is not None:
                    try:
                        raw = bpy_module.path.abspath(raw)
                    except Exception:
                        pass
                return str(raw)
            return ""
        # Follow through Normal Map or Color/Image helper nodes.
        next_node = None
        for inp_name in ("Color", "Image", "Height", "Vector"):
            inp = node.inputs.get(inp_name) if hasattr(node, "inputs") else None
            if inp is not None and getattr(inp, "is_linked", False) and inp.links:
                next_node = inp.links[0].from_node
                break
        node = next_node
    return ""


def extract_principled_material(
    bpy_material: Any,
    *,
    resource_root: str | None = None,
    bpy_module: Any = None,
) -> MaterialSpec:
    """Extract a ``MaterialSpec`` from a Blender 4.x ``Principled BSDF`` material."""
    name = str(getattr(bpy_material, "name", "Material"))
    spec = MaterialSpec(
        name=name,
        double_sided=not bool(getattr(bpy_material, "use_backface_culling", True)),
    )

    surface_method = getattr(bpy_material, "surface_render_method", None)
    blend_method = str(getattr(bpy_material, "blend_method", "OPAQUE")).upper()
    if surface_method is not None:
        sm = str(surface_method).upper()
        if sm == "BLENDED":
            spec.alpha_mode = "BLEND"
        elif blend_method == "CLIP":
            spec.alpha_mode = "MASK"
            spec.alpha_cutoff = float(getattr(bpy_material, "alpha_threshold", 0.5))
        else:
            spec.alpha_mode = "OPAQUE"
    elif blend_method == "BLEND":
        spec.alpha_mode = "BLEND"
    elif blend_method == "CLIP":
        spec.alpha_mode = "MASK"
        spec.alpha_cutoff = float(getattr(bpy_material, "alpha_threshold", 0.5))
    else:
        spec.alpha_mode = "OPAQUE"

    node_tree = getattr(bpy_material, "node_tree", None)
    if not getattr(bpy_material, "use_nodes", False) or node_tree is None:
        dc = getattr(bpy_material, "diffuse_color", (1.0, 1.0, 1.0, 1.0))
        spec.base_color = (float(dc[0]), float(dc[1]), float(dc[2]), float(dc[3] if len(dc) > 3 else 1.0))
        spec.metallic = float(getattr(bpy_material, "metallic", 0.0))
        spec.roughness = float(getattr(bpy_material, "roughness", 0.5))
        return spec

    bsdf = None
    for node in getattr(node_tree, "nodes", ()):
        if getattr(node, "type", "") == "BSDF_PRINCIPLED":
            bsdf = node
            break
    if bsdf is None:
        return spec

    inputs = bsdf.inputs

    def _get_input(names: Sequence[str]) -> Any:
        for n in names:
            if n in inputs:
                return inputs[n]
        return None

    bc_in = _get_input(("Base Color",))
    if bc_in is not None:
        dv = tuple(bc_in.default_value)
        alpha_in = _get_input(("Alpha",))
        alpha = float(alpha_in.default_value) if alpha_in is not None else float(dv[3] if len(dv) > 3 else 1.0)
        spec.base_color = (float(dv[0]), float(dv[1]), float(dv[2]), alpha)
        if alpha < 0.999 and spec.alpha_mode == "OPAQUE":
            spec.alpha_mode = "BLEND"
        tex = _find_linked_image_path(bc_in, bpy_module=bpy_module)
        if tex:
            try:
                spec.textures["baseColor"] = sanitize_relative_path(tex, resource_root=resource_root)
            except ValueError:
                pass

    met_tex = ""
    met_in = _get_input(("Metallic",))
    if met_in is not None:
        spec.metallic = float(met_in.default_value)
        tex = _find_linked_image_path(met_in, bpy_module=bpy_module)
        if tex:
            try:
                met_tex = sanitize_relative_path(tex, resource_root=resource_root)
                spec.textures["metallicRoughness"] = met_tex
            except ValueError:
                pass

    rough_in = _get_input(("Roughness",))
    if rough_in is not None:
        spec.roughness = float(rough_in.default_value)
        tex = _find_linked_image_path(rough_in, bpy_module=bpy_module)
        if tex:
            try:
                rough_tex = sanitize_relative_path(tex, resource_root=resource_root)
                if "metallicRoughness" not in spec.textures:
                    spec.textures["metallicRoughness"] = rough_tex
                elif rough_tex != met_tex:
                    spec.warnings.append(
                        f"Material {name!r} wires separate Metallic ({met_tex}) and Roughness "
                        f"({rough_tex}) textures; pack into one ORM texture (G=roughness, B=metallic) for glTF."
                    )
            except ValueError:
                pass

    em_in = _get_input(("Emission Color", "Emission"))
    if em_in is not None:
        ev = tuple(em_in.default_value)
        spec.emissive = (float(ev[0]), float(ev[1]), float(ev[2]))
        tex = _find_linked_image_path(em_in, bpy_module=bpy_module)
        if tex:
            try:
                spec.textures["emissive"] = sanitize_relative_path(tex, resource_root=resource_root)
            except ValueError:
                pass

    em_str_in = _get_input(("Emission Strength",))
    if em_str_in is not None:
        spec.emissive_strength = float(em_str_in.default_value)

    ior_in = _get_input(("IOR",))
    if ior_in is not None:
        spec.ior = float(ior_in.default_value)

    norm_in = _get_input(("Normal",))
    if norm_in is not None and getattr(norm_in, "is_linked", False) and norm_in.links:
        from_node = norm_in.links[0].from_node
        if getattr(from_node, "type", "") == "NORMAL_MAP" and "Strength" in from_node.inputs:
            spec.normal_scale = float(from_node.inputs["Strength"].default_value)
        tex = _find_linked_image_path(norm_in, bpy_module=bpy_module)
        if tex:
            try:
                spec.textures["normal"] = sanitize_relative_path(tex, resource_root=resource_root)
            except ValueError:
                pass

    return spec


def write_material_sidecars(
    specs: Sequence[MaterialSpec],
    output_dir: str,
    *,
    resource_root: str | None = None,
) -> dict[str, str]:
    """Write one deterministic ``.material.yaml`` file per material into ``output_dir``.

    Returns a mapping ``{material_name: relative_path_from_resource_root}`` (or
    filename when ``resource_root`` is None).
    """
    os.makedirs(output_dir, exist_ok=True)
    written: dict[str, str] = {}
    used_files: set[str] = set()
    for spec in sorted(specs, key=lambda s: s.name):
        fname = material_filename(spec.name)
        base_slug = fname[: -len(".material.yaml")]
        counter = 2
        while fname in used_files:
            fname = f"{base_slug}_{counter}.material.yaml"
            counter += 1
        used_files.add(fname)

        dest = os.path.join(output_dir, fname)
        content = render_material_yaml(spec, resource_root=resource_root)
        with open(dest, "w", encoding="utf-8", newline="\n") as fh:
            fh.write(content)
        if resource_root:
            written[spec.name] = sanitize_relative_path(dest, resource_root=resource_root)
        else:
            written[spec.name] = fname
    return written
