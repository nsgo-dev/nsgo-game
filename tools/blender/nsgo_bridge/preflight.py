"""Pure-Python pre-flight validation, authoring metadata builders, and Blender auto-fix helpers.

All core checks, weight normalization, Pose Marker -> action["events"] conversion,
and collider/LOD/socket metadata builders are decoupled from ``bpy`` so they can be
tested directly with ``python3 -m unittest`` without a Blender installation.
"""

from __future__ import annotations

from dataclasses import dataclass, field
import math
from typing import Any, Iterable, Sequence

# Exact suffix mapping matching pkg/gltf/collider.go.
COLLIDER_SHAPES: tuple[str, ...] = (
    "trimesh",
    "box",
    "sphere",
    "capsule",
    "convex",
)

_COLLIDER_SUFFIXES: dict[tuple[str, bool], str] = {
    ("trimesh", False): "-colonly",
    ("trimesh", True): "-col",
    ("box", False): "-boxcolonly",
    ("box", True): "-boxcol",
    ("sphere", False): "-spherecolonly",
    ("sphere", True): "-spherecol",
    ("capsule", False): "-capsulecolonly",
    ("capsule", True): "-capsulecol",
    ("convex", False): "-convcolonly",
    ("convex", True): "-convcol",
}

_ALL_COLLIDER_SUFFIXES: tuple[str, ...] = (
    "-capsulecolonly",
    "-spherecolonly",
    "-convcolonly",
    "-boxcolonly",
    "-capsulecol",
    "-spherecol",
    "-convcol",
    "-boxcol",
    "-colonly",
    "-col",
)


@dataclass(frozen=True)
class PreflightIssue:
    """Single diagnostic produced by NSGo Bridge pre-flight validation."""

    severity: str  # "error" or "warning"
    code: str
    object_name: str
    message: str
    fixable: bool = False

    def to_dict(self) -> dict[str, Any]:
        return {
            "severity": self.severity,
            "code": self.code,
            "object": self.object_name,
            "message": self.message,
            "fixable": self.fixable,
        }


@dataclass
class PreflightReport:
    """Aggregated pre-flight diagnostics and applied auto-fixes."""

    issues: list[PreflightIssue] = field(default_factory=list)
    fixes_applied: list[str] = field(default_factory=list)

    @property
    def errors(self) -> list[PreflightIssue]:
        return [i for i in self.issues if i.severity == "error"]

    @property
    def warnings(self) -> list[PreflightIssue]:
        return [i for i in self.issues if i.severity == "warning"]

    def ok(self, strict: bool = False) -> bool:
        if self.errors:
            return False
        if strict and self.warnings:
            return False
        return True

    def to_dict(self) -> dict[str, Any]:
        return {
            "ok": self.ok(strict=False),
            "issues": [i.to_dict() for i in self.issues],
            "fixes_applied": list(self.fixes_applied),
        }

    def format_text(self) -> str:
        lines: list[str] = []
        for fix in self.fixes_applied:
            lines.append(f"[FIXED] {fix}")
        for issue in self.issues:
            prefix = f"{issue.severity.upper()} [{issue.code}]"
            if issue.object_name:
                lines.append(f"{prefix} ({issue.object_name}): {issue.message}")
            else:
                lines.append(f"{prefix}: {issue.message}")
        if not lines:
            return "Pre-flight OK: no issues found."
        return "\n".join(lines)


def _is_finite(value: float) -> bool:
    return math.isfinite(float(value))


def check_metric_units(unit_system: str, scale_length: float) -> list[PreflightIssue]:
    """Validate that Blender scene units are Metric with scale_length == 1.0."""
    issues: list[PreflightIssue] = []
    if str(unit_system).upper() != "METRIC":
        issues.append(
            PreflightIssue(
                severity="error",
                code="UNIT_SYSTEM",
                object_name="",
                message=f"Scene unit system is {unit_system!r}; expected 'METRIC' (1.0 = 1 m).",
                fixable=True,
            )
        )
    if not _is_finite(scale_length) or abs(float(scale_length) - 1.0) > 1e-6:
        issues.append(
            PreflightIssue(
                severity="error",
                code="UNIT_SCALE",
                object_name="",
                message=f"Scene unit scale_length is {scale_length!r}; expected 1.0.",
                fixable=True,
            )
        )
    return issues


def check_forward_convention(
    forward_axis: str = "-Y",
    up_axis: str = "+Z",
    export_yup: bool = True,
) -> list[PreflightIssue]:
    """Verify Blender scene forward/up orientation maps cleanly to NSGo (-Z forward, +Y up)."""
    issues: list[PreflightIssue] = []
    norm_fwd = forward_axis.strip().upper()
    norm_up = up_axis.strip().upper()
    if norm_fwd not in ("-Y", "NEGATIVE_Y"):
        issues.append(
            PreflightIssue(
                severity="warning",
                code="FORWARD_AXIS",
                object_name="",
                message=(
                    f"Forward axis is {forward_axis!r}; orient models facing '-Y' in Blender "
                    "so +Y Up glTF export maps front to NSGo '-Z'."
                ),
                fixable=False,
            )
        )
    if norm_up not in ("+Z", "Z", "POSITIVE_Z"):
        issues.append(
            PreflightIssue(
                severity="warning",
                code="UP_AXIS",
                object_name="",
                message=f"Up axis is {up_axis!r}; expected '+Z' in Blender.",
                fixable=False,
            )
        )
    if not export_yup:
        issues.append(
            PreflightIssue(
                severity="error",
                code="EXPORT_YUP",
                object_name="",
                message="glTF export must enable +Y Up (export_yup=True) for NSGo.",
                fixable=True,
            )
        )
    return issues


def check_object_scale(
    object_name: str,
    scale: Sequence[float],
    tolerance: float = 1e-4,
) -> list[PreflightIssue]:
    """Detect negative scales (winding flip) and unapplied non-unit/non-uniform scales."""
    if len(scale) != 3:
        return [
            PreflightIssue(
                severity="error",
                code="INVALID_SCALE",
                object_name=object_name,
                message=f"Scale must have 3 components, got {len(scale)}.",
                fixable=False,
            )
        ]
    sx, sy, sz = float(scale[0]), float(scale[1]), float(scale[2])
    if not (_is_finite(sx) and _is_finite(sy) and _is_finite(sz)):
        return [
            PreflightIssue(
                severity="error",
                code="NON_FINITE_SCALE",
                object_name=object_name,
                message=f"Scale contains non-finite values: ({sx}, {sy}, {sz}).",
                fixable=False,
            )
        ]

    issues: list[PreflightIssue] = []
    if sx < 0.0 or sy < 0.0 or sz < 0.0:
        issues.append(
            PreflightIssue(
                severity="error",
                code="NEGATIVE_SCALE",
                object_name=object_name,
                message=(
                    f"Object has negative scale ({sx:.4g}, {sy:.4g}, {sz:.4g}), "
                    "which flips triangle winding. Apply scale and recalculate normals."
                ),
                fixable=True,
            )
        )
        return issues

    if abs(sx) <= tolerance or abs(sy) <= tolerance or abs(sz) <= tolerance:
        issues.append(
            PreflightIssue(
                severity="error",
                code="ZERO_SCALE",
                object_name=object_name,
                message=f"Object has near-zero scale ({sx:.4g}, {sy:.4g}, {sz:.4g}).",
                fixable=False,
            )
        )
        return issues

    if max(abs(sx - sy), abs(sy - sz), abs(sx - sz)) > tolerance:
        issues.append(
            PreflightIssue(
                severity="warning",
                code="NON_UNIFORM_SCALE",
                object_name=object_name,
                message=(
                    f"Object has unapplied non-uniform scale ({sx:.4g}, {sy:.4g}, {sz:.4g}). "
                    "Apply Rotation & Scale (Ctrl+A) before export."
                ),
                fixable=True,
            )
        )
    elif max(abs(sx - 1.0), abs(sy - 1.0), abs(sz - 1.0)) > tolerance:
        issues.append(
            PreflightIssue(
                severity="warning",
                code="UNAPPLIED_SCALE",
                object_name=object_name,
                message=(
                    f"Object has unapplied scale ({sx:.4g}, {sy:.4g}, {sz:.4g}); "
                    "expected (1, 1, 1)."
                ),
                fixable=True,
            )
        )
    return issues


def _cross(a: Sequence[float], b: Sequence[float]) -> tuple[float, float, float]:
    return (
        a[1] * b[2] - a[2] * b[1],
        a[2] * b[0] - a[0] * b[2],
        a[0] * b[1] - a[1] * b[0],
    )


def _dot(a: Sequence[float], b: Sequence[float]) -> float:
    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]


def _sub(a: Sequence[float], b: Sequence[float]) -> tuple[float, float, float]:
    return (a[0] - b[0], a[1] - b[1], a[2] - b[2])


def mesh_signed_volume(
    vertices: Sequence[Sequence[float]],
    polygons: Sequence[Sequence[int]],
) -> float:
    """Compute signed volume of a closed triangle/polygon mesh via fan triangulation.

    Positive volume indicates CCW outward winding; negative volume indicates
    inverted (inside-out) winding.
    """
    vol6 = 0.0
    n_verts = len(vertices)
    for poly in polygons:
        if len(poly) < 3:
            continue
        i0 = poly[0]
        if i0 < 0 or i0 >= n_verts:
            continue
        v0 = vertices[i0]
        for k in range(1, len(poly) - 1):
            i1, i2 = poly[k], poly[k + 1]
            if i1 < 0 or i1 >= n_verts or i2 < 0 or i2 >= n_verts:
                continue
            v1 = vertices[i1]
            v2 = vertices[i2]
            vol6 += _dot(v0, _cross(v1, v2))
    return vol6 / 6.0


def _is_watertight_manifold(polygons: Sequence[Sequence[int]]) -> bool:
    """Return True when every undirected edge is shared by exactly two polygons."""
    edge_counts: dict[tuple[int, int], int] = {}
    for poly in polygons:
        m = len(poly)
        if m < 3:
            continue
        for idx in range(m):
            a = poly[idx]
            b = poly[(idx + 1) % m]
            if a == b:
                continue
            key = (a, b) if a < b else (b, a)
            edge_counts[key] = edge_counts.get(key, 0) + 1
    if not edge_counts:
        return False
    return all(count == 2 for count in edge_counts.values())


def _polygon_newell_normal(
    vertices: Sequence[Sequence[float]],
    poly: Sequence[int],
) -> tuple[float, float, float] | None:
    """Compute an unnormalized polygon normal via Newell's method (robust for concave n-gons)."""
    m = len(poly)
    if m < 3:
        return None
    n_verts = len(vertices)
    nx = 0.0
    ny = 0.0
    nz = 0.0
    for idx in range(m):
        i0 = poly[idx]
        i1 = poly[(idx + 1) % m]
        if i0 < 0 or i0 >= n_verts or i1 < 0 or i1 >= n_verts:
            return None
        v0 = vertices[i0]
        v1 = vertices[i1]
        nx += (v0[1] - v1[1]) * (v0[2] + v1[2])
        ny += (v0[2] - v1[2]) * (v0[0] + v1[0])
        nz += (v0[0] - v1[0]) * (v0[1] + v1[1])
    return (nx, ny, nz)


def check_inverted_normals(
    object_name: str,
    vertices: Sequence[Sequence[float]],
    polygons: Sequence[Sequence[int]],
    face_normals: Sequence[Sequence[float]] | None = None,
) -> list[PreflightIssue]:
    """Detect inverted face winding on closed meshes and normal/winding mismatches."""
    issues: list[PreflightIssue] = []
    if not vertices or not polygons:
        return issues

    if face_normals is not None and len(face_normals) == len(polygons):
        inverted_faces = 0
        for poly, nrm in zip(polygons, face_normals):
            geo = _polygon_newell_normal(vertices, poly)
            if geo is None:
                continue
            if _dot(geo, nrm) < -1e-7:
                inverted_faces += 1
        if inverted_faces > 0:
            issues.append(
                PreflightIssue(
                    severity="error",
                    code="INVERTED_NORMALS",
                    object_name=object_name,
                    message=(
                        f"{inverted_faces} face(s) have normals opposing CCW winding. "
                        "Recalculate Outside (Shift+N)."
                    ),
                    fixable=True,
                )
            )

    if _is_watertight_manifold(polygons):
        vol = mesh_signed_volume(vertices, polygons)
        if vol < -1e-7:
            issues.append(
                PreflightIssue(
                    severity="error",
                    code="INVERTED_WINDING",
                    object_name=object_name,
                    message=(
                        f"Closed mesh has negative signed volume ({vol:.6g}), indicating "
                        "inside-out face orientation. Recalculate Outside (Shift+N)."
                    ),
                    fixable=True,
                )
            )
    return issues


def limit_and_normalize_weights(
    vertex_weights: Sequence[tuple[int, float]],
    max_influences: int = 4,
) -> list[tuple[int, float]]:
    """Apply Limit Total (4) and Normalize All deterministically to one vertex's weights.

    Drops non-finite and non-positive weights, keeps the top ``max_influences``
    ordered by descending weight (breaking ties deterministically by ascending
    bone/group index), and normalizes the kept weights so they sum to ``1.0``.
    """
    if max_influences <= 0:
        return []
    merged: dict[int, float] = {}
    for group_idx, weight in vertex_weights:
        w = float(weight)
        if not math.isfinite(w) or w <= 0.0:
            continue
        idx = int(group_idx)
        merged[idx] = merged.get(idx, 0.0) + w

    if not merged:
        return []

    ranked = sorted(merged.items(), key=lambda item: (-item[1], item[0]))
    kept = ranked[:max_influences]
    total = sum(w for _, w in kept)
    if total <= 0.0 or not math.isfinite(total):
        return []
    return [(idx, w / total) for idx, w in kept]


def check_vertex_weights(
    object_name: str,
    vertices_weights: Sequence[Sequence[tuple[int, float]]],
    max_influences: int = 4,
    sum_tolerance: float = 1e-3,
) -> list[PreflightIssue]:
    """Check whether any skinned vertex exceeds max_influences or is unnormalized."""
    over_limit = 0
    unnormalized = 0
    for vw in vertices_weights:
        positive = [(idx, float(w)) for idx, w in vw if math.isfinite(float(w)) and float(w) > 1e-7]
        if not positive:
            continue
        if len(positive) > max_influences:
            over_limit += 1
        total = sum(w for _, w in positive)
        if abs(total - 1.0) > sum_tolerance:
            unnormalized += 1

    issues: list[PreflightIssue] = []
    if over_limit > 0:
        issues.append(
            PreflightIssue(
                severity="warning",
                code="SKIN_INFLUENCES",
                object_name=object_name,
                message=(
                    f"{over_limit} vertex/vertices have more than {max_influences} bone influences; "
                    "run Limit Total (4) + Normalize All."
                ),
                fixable=True,
            )
        )
    if unnormalized > 0:
        issues.append(
            PreflightIssue(
                severity="warning",
                code="SKIN_UNNORMALIZED",
                object_name=object_name,
                message=(
                    f"{unnormalized} vertex/vertices have unnormalized skin weights (sum != 1.0); "
                    "run Normalize All."
                ),
                fixable=True,
            )
        )
    return issues


def pose_markers_to_events(
    markers: Iterable[tuple[float, str]],
    fps: float,
    start_frame: float = 0.0,
) -> list[dict[str, Any]]:
    """Convert Blender Action Pose Markers into NSGo ``action["events"]`` records.

    Returns deterministically sorted ``[{"time": <seconds>, "name": "<marker>"}]``
    matching ``pkg/anim3d/events.go``.
    """
    if not _is_finite(fps) or float(fps) <= 0.0:
        raise ValueError(f"fps must be positive and finite, got {fps!r}")
    if not _is_finite(start_frame):
        raise ValueError(f"start_frame must be finite, got {start_frame!r}")

    fps_f = float(fps)
    start_f = float(start_frame)
    items: list[tuple[float, str]] = []
    for frame, raw_name in markers:
        name = str(raw_name).strip()
        if not name:
            continue
        frame_f = float(frame)
        if not _is_finite(frame_f):
            continue
        t = round((frame_f - start_f) / fps_f, 6)
        if t < 0.0:
            t = 0.0
        # Avoid negative zero (-0.0) in JSON output.
        if t == 0.0:
            t = 0.0
        items.append((t, name))

    items.sort(key=lambda pair: (pair[0], pair[1]))
    return [{"time": t, "name": name} for t, name in items]


def strip_collider_suffix(name: str) -> str:
    """Remove any existing NSGo collider suffix from an object name."""
    candidate = name.strip()
    lower = candidate.lower()
    for suffix in _ALL_COLLIDER_SUFFIXES:
        if lower.endswith(suffix):
            return candidate[: -len(suffix)]
    return candidate


def build_collider_name(base_name: str, shape: str = "trimesh", draw: bool = False) -> str:
    """Build a canonical collider object name matching ``pkg/gltf/collider.go``."""
    shape_norm = shape.strip().lower()
    if shape_norm not in COLLIDER_SHAPES:
        raise ValueError(f"unknown collider shape {shape!r}; expected one of {COLLIDER_SHAPES}")
    clean_base = strip_collider_suffix(base_name)
    if not clean_base:
        clean_base = "Collider"
    return clean_base + _COLLIDER_SUFFIXES[(shape_norm, bool(draw))]


def build_collider_extras(
    shape: str = "trimesh",
    *,
    draw: bool = False,
    trigger: bool = False,
    tag: str = "",
    center: Sequence[float] | None = None,
    half_extents: Sequence[float] | None = None,
    radius: float | None = None,
    height: float | None = None,
    friction: float | None = None,
    restitution: float | None = None,
    layer: int | None = None,
    mask: int | None = None,
) -> dict[str, Any]:
    """Build a structured ``extras.collider`` dict matching ``pkg/gltf/collider.go``."""
    shape_norm = shape.strip().lower()
    if shape_norm not in COLLIDER_SHAPES:
        raise ValueError(f"unknown collider shape {shape!r}; expected one of {COLLIDER_SHAPES}")

    out: dict[str, Any] = {
        "shape": shape_norm,
        "draw": bool(draw),
    }
    if trigger:
        out["trigger"] = True
    if tag.strip():
        out["tag"] = tag.strip()
    if center is not None:
        if len(center) != 3 or not all(_is_finite(v) for v in center):
            raise ValueError("center must be 3 finite numbers")
        out["center"] = [float(v) for v in center]
    if half_extents is not None:
        if len(half_extents) != 3 or any((not _is_finite(v) or float(v) < 0.0) for v in half_extents):
            raise ValueError("half_extents must be 3 non-negative finite numbers")
        out["halfExtents"] = [float(v) for v in half_extents]
    if radius is not None:
        if not _is_finite(radius) or float(radius) <= 0.0:
            raise ValueError("radius must be > 0")
        out["radius"] = float(radius)
    if height is not None:
        if not _is_finite(height) or float(height) <= 0.0:
            raise ValueError("height must be > 0")
        out["height"] = float(height)
    if friction is not None:
        if not _is_finite(friction) or float(friction) < 0.0:
            raise ValueError("friction must be >= 0")
        out["friction"] = float(friction)
    if restitution is not None:
        if not _is_finite(restitution) or not (0.0 <= float(restitution) <= 1.0):
            raise ValueError("restitution must be in [0, 1]")
        out["restitution"] = float(restitution)
    if layer is not None:
        if int(layer) < 0:
            raise ValueError("layer must be >= 0")
        out["layer"] = int(layer)
    if mask is not None:
        if int(mask) < 0:
            raise ValueError("mask must be >= 0")
        out["mask"] = int(mask)
    return out


def build_lod_name(base_name: str, level: int) -> str:
    """Build a canonical ``<Base>_LOD<N>`` node name matching ``pkg/gltf/lod.go``."""
    clean_base = base_name.strip()
    if not clean_base:
        raise ValueError("LOD base_name must not be empty")
    if int(level) < 0:
        raise ValueError(f"LOD level must be >= 0, got {level}")
    # Strip any existing _LOD<N> suffix before appending the new level.
    lower = clean_base.lower()
    idx = lower.rfind("_lod")
    if idx > 0 and clean_base[idx + 4 :].isdigit():
        clean_base = clean_base[:idx]
    return f"{clean_base}_LOD{int(level)}"


def build_msft_lod_metadata(
    lod_node_indices: Sequence[int],
    screen_coverage: Sequence[float] | None = None,
) -> tuple[dict[str, Any], dict[str, Any]]:
    """Build ``MSFT_lod`` extension and ``extras.MSFT_screencoverage`` payloads.

    Matches ``pkg/gltf/lod.go`` validation rules:
    - ``ids`` is a non-empty list of unique non-negative node indices (LOD1, LOD2, ...).
    - ``MSFT_screencoverage`` holds finite values in ``[0, 1]`` (LOD0, LOD1, ...).
    """
    ids: list[int] = []
    seen: set[int] = set()
    for raw in lod_node_indices:
        idx = int(raw)
        if idx < 0:
            raise ValueError(f"MSFT_lod node index must be >= 0, got {idx}")
        if idx in seen:
            raise ValueError(f"MSFT_lod duplicate node index {idx}")
        seen.add(idx)
        ids.append(idx)
    if not ids:
        raise ValueError("MSFT_lod ids must not be empty")

    ext_payload = {"MSFT_lod": {"ids": ids}}
    extras_payload: dict[str, Any] = {}
    if screen_coverage is not None:
        cov: list[float] = []
        for raw_c in screen_coverage:
            c = float(raw_c)
            if not _is_finite(c) or not (0.0 <= c <= 1.0):
                raise ValueError(f"MSFT_screencoverage value {raw_c!r} must be in [0, 1]")
            cov.append(round(c, 6))
        if cov:
            extras_payload["MSFT_screencoverage"] = cov
    return ext_payload, extras_payload


def build_socket_name(socket_name: str, style: str = "prefix") -> str:
    """Build a canonical socket node name (``Socket_<Name>`` or ``<Name>-socket``)."""
    clean = socket_name.strip()
    if clean.lower().startswith("socket_"):
        clean = clean[len("socket_") :].strip()
    if clean.lower().endswith("-socket"):
        clean = clean[: -len("-socket")].strip()
    if not clean:
        raise ValueError("socket_name must not be empty")
    if style == "suffix":
        return f"{clean}-socket"
    return f"Socket_{clean}"


def build_socket_extras(
    name: str,
    *,
    bone: str = "",
    tags: Iterable[str] | None = None,
    tags_as_csv: bool = False,
    offset: Sequence[float] | None = None,
    rotation: Sequence[float] | None = None,
    scale: Sequence[float] | None = None,
) -> dict[str, Any]:
    """Build a canonical ``extras.socket`` dict matching ``pkg/gltf/socket.go``.

    When ``tags_as_csv=True``, encodes ``tags`` as a comma-separated string so
    it can be assigned directly to a Blender ``IDPropertyGroup`` (which rejects
    ``list[str]`` values); ``pkg/gltf/socket.go`` accepts both array and CSV forms.
    """
    clean_name = name.strip()
    if not clean_name:
        raise ValueError("socket name must not be empty")
    out: dict[str, Any] = {"name": clean_name}
    if bone.strip():
        out["bone"] = bone.strip()
    if tags is not None:
        norm_tags = sorted({str(t).strip() for t in tags if str(t).strip()})
        if norm_tags:
            out["tags"] = ", ".join(norm_tags) if tags_as_csv else norm_tags
    if offset is not None:
        if len(offset) != 3 or not all(_is_finite(v) for v in offset):
            raise ValueError("socket offset must be 3 finite numbers")
        out["offset"] = [float(v) for v in offset]
    if rotation is not None:
        if len(rotation) != 4 or not all(_is_finite(v) for v in rotation):
            raise ValueError("socket rotation must be 4 finite numbers [x, y, z, w]")
        q = [float(v) for v in rotation]
        length = math.sqrt(sum(v * v for v in q))
        if length <= 1e-12:
            raise ValueError("socket rotation quaternion must be non-zero")
        out["rotation"] = [round(v / length, 6) for v in q]
    if scale is not None:
        if len(scale) != 3 or not all(_is_finite(v) for v in scale):
            raise ValueError("socket scale must be 3 finite numbers")
        out["scale"] = [float(v) for v in scale]
    return out


def sync_blender_pose_markers(scene: Any, actions: Iterable[Any]) -> int:
    """Write Pose Markers on Blender Actions into ``action["events"]``.

    Returns the number of actions updated.
    """
    fps = float(scene.render.fps) / float(scene.render.fps_base or 1.0)
    updated = 0
    for action in actions:
        pose_markers = getattr(action, "pose_markers", None)
        if not pose_markers:
            continue
        frame_range = getattr(action, "frame_range", (0.0, 0.0))
        start_frame = float(frame_range[0]) if frame_range else 0.0
        pairs = [(m.frame, m.name) for m in pose_markers]
        events = pose_markers_to_events(pairs, fps=fps, start_frame=start_frame)
        if events:
            action["events"] = events
            updated += 1
    return updated


def _safe_set_mode(bpy_module: Any, mode: str) -> None:
    try:
        ops_obj = getattr(getattr(bpy_module, "ops", None), "object", None)
        mode_set = getattr(ops_obj, "mode_set", None)
        if mode_set is not None:
            mode_set(mode=mode)
    except Exception:
        pass


def run_blender_preflight(
    scene: Any,
    objects: Sequence[Any],
    actions: Iterable[Any] = (),
    *,
    auto_fix: bool = False,
    export_yup: bool = True,
    bpy_module: Any = None,
) -> PreflightReport:
    """Run all NSGo pre-flight checks against a live Blender scene (or mock objects).

    When ``auto_fix=True``, fixes metric units, applies object transforms,
    recalculates outward normals on inverted meshes, enforces Limit Total (4)
    + Normalize All on skinned meshes, and syncs Pose Markers to ``action["events"]``,
    while preserving and restoring the caller's object selection, active object,
    and interaction mode.
    """
    report = PreflightReport()

    unit_settings = scene.unit_settings
    if auto_fix:
        if str(unit_settings.system).upper() != "METRIC":
            unit_settings.system = "METRIC"
            report.fixes_applied.append("Set scene unit system to METRIC")
        if abs(float(unit_settings.scale_length) - 1.0) > 1e-6:
            unit_settings.scale_length = 1.0
            report.fixes_applied.append("Set scene unit scale_length to 1.0")

    report.issues.extend(
        check_metric_units(unit_settings.system, unit_settings.scale_length)
    )
    report.issues.extend(check_forward_convention("-Y", "+Z", export_yup=export_yup))

    # Preserve selection, active object, and mode across any auto-fix operations.
    saved_state = False
    prev_selected: list[Any] = []
    prev_active: Any = None
    prev_mode: str = "OBJECT"
    if auto_fix and bpy_module is not None:
        ctx = getattr(bpy_module, "context", None)
        if ctx is not None:
            saved_state = True
            prev_selected = list(getattr(ctx, "selected_objects", ()) or ())
            view_layer = getattr(ctx, "view_layer", None)
            prev_active = (
                getattr(getattr(view_layer, "objects", None), "active", None)
                if view_layer is not None
                else getattr(ctx, "active_object", None)
            )
            prev_mode = str(getattr(prev_active, "mode", None) or getattr(ctx, "mode", "OBJECT") or "OBJECT")
            if prev_mode != "OBJECT":
                _safe_set_mode(bpy_module, "OBJECT")

    try:
        for obj in objects:
            obj_type = getattr(obj, "type", "")
            if obj_type not in ("MESH", "ARMATURE", "EMPTY"):
                continue
            scale_issues = check_object_scale(obj.name, tuple(obj.scale))
            if (
                auto_fix
                and any(i.fixable for i in scale_issues)
                and bpy_module is not None
                and obj_type in ("MESH", "ARMATURE")
            ):
                try:
                    _safe_set_mode(bpy_module, "OBJECT")
                    bpy_module.ops.object.select_all(action="DESELECT")
                    obj.select_set(True)
                    bpy_module.context.view_layer.objects.active = obj
                    bpy_module.ops.object.transform_apply(location=False, rotation=True, scale=True)
                    report.fixes_applied.append(f"Applied Rotation & Scale on {obj.name}")
                    scale_issues = check_object_scale(obj.name, tuple(obj.scale))
                except Exception:
                    pass
            report.issues.extend(scale_issues)

            if obj_type == "MESH" and getattr(obj, "data", None) is not None:
                mesh = obj.data
                verts = [tuple(v.co) for v in getattr(mesh, "vertices", ())]
                polys = [tuple(p.vertices) for p in getattr(mesh, "polygons", ())]
                normals = [tuple(p.normal) for p in getattr(mesh, "polygons", ())]
                norm_issues = check_inverted_normals(obj.name, verts, polys, normals)
                if auto_fix and any(i.fixable for i in norm_issues) and bpy_module is not None:
                    try:
                        _safe_set_mode(bpy_module, "OBJECT")
                        bpy_module.ops.object.select_all(action="DESELECT")
                        obj.select_set(True)
                        bpy_module.context.view_layer.objects.active = obj
                        bpy_module.ops.object.mode_set(mode="EDIT")
                        try:
                            bpy_module.ops.mesh.select_all(action="SELECT")
                            bpy_module.ops.mesh.normals_make_consistent(inside=False)
                        finally:
                            _safe_set_mode(bpy_module, "OBJECT")
                        report.fixes_applied.append(f"Recalculated outward normals on {obj.name}")
                        verts = [tuple(v.co) for v in mesh.vertices]
                        polys = [tuple(p.vertices) for p in mesh.polygons]
                        normals = [tuple(p.normal) for p in mesh.polygons]
                        norm_issues = check_inverted_normals(obj.name, verts, polys, normals)
                    except Exception:
                        _safe_set_mode(bpy_module, "OBJECT")
                report.issues.extend(norm_issues)

                vertex_groups = getattr(obj, "vertex_groups", None)
                if vertex_groups:
                    vw_list = [
                        [(g.group, g.weight) for g in getattr(v, "groups", ())]
                        for v in getattr(mesh, "vertices", ())
                    ]
                    skin_issues = check_vertex_weights(obj.name, vw_list, max_influences=4)
                    if auto_fix and any(i.fixable for i in skin_issues) and bpy_module is not None:
                        try:
                            _safe_set_mode(bpy_module, "OBJECT")
                            bpy_module.ops.object.select_all(action="DESELECT")
                            obj.select_set(True)
                            bpy_module.context.view_layer.objects.active = obj
                            bpy_module.ops.object.mode_set(mode="WEIGHT_PAINT")
                            try:
                                bpy_module.ops.object.vertex_group_limit_total(limit=4)
                                bpy_module.ops.object.vertex_group_normalize_all(lock_active=False)
                            finally:
                                _safe_set_mode(bpy_module, "OBJECT")
                            report.fixes_applied.append(
                                f"Ran Limit Total (4) + Normalize All on {obj.name}"
                            )
                            vw_list = [
                                [(g.group, g.weight) for g in getattr(v, "groups", ())]
                                for v in mesh.vertices
                            ]
                            skin_issues = check_vertex_weights(obj.name, vw_list, max_influences=4)
                        except Exception:
                            _safe_set_mode(bpy_module, "OBJECT")
                    report.issues.extend(skin_issues)
    finally:
        if saved_state and bpy_module is not None:
            try:
                _safe_set_mode(bpy_module, "OBJECT")
                ops_obj = getattr(getattr(bpy_module, "ops", None), "object", None)
                select_all = getattr(ops_obj, "select_all", None)
                if select_all is not None:
                    select_all(action="DESELECT")
                for sel_obj in prev_selected:
                    sel_fn = getattr(sel_obj, "select_set", None)
                    if sel_fn is not None:
                        sel_fn(True)
                view_layer = getattr(getattr(bpy_module, "context", None), "view_layer", None)
                if view_layer is not None and getattr(view_layer, "objects", None) is not None:
                    view_layer.objects.active = prev_active
                if prev_mode and prev_mode != "OBJECT" and prev_active is not None:
                    _safe_set_mode(bpy_module, prev_mode)
            except Exception:
                pass

    if auto_fix and actions:
        synced = sync_blender_pose_markers(scene, actions)
        if synced > 0:
            report.fixes_applied.append(f"Synced Pose Markers to action['events'] on {synced} action(s)")

    return report
