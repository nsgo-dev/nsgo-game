"""Official Blender 4.x+ export and authoring bridge for NSGo Game."""

from __future__ import annotations

bl_info = {
    "name": "NSGo Bridge",
    "author": "NSGo Team",
    "version": (1, 0, 0),
    "blender": (4, 0, 0),
    "location": "View3D > Sidebar > NSGo Bridge",
    "description": (
        "Pre-flight validation, collider/LOD/socket authoring, deterministic .glb "
        "and .material.yaml/.import.yaml sidecar export, and game check integration."
    ),
    "category": "Import-Export",
}

__all__ = [
    "bl_info",
    "register",
    "unregister",
]


def register() -> None:
    """Register NSGo Bridge Blender properties, operators, and N-panel UI."""
    from . import panels

    panels.register()


def unregister() -> None:
    """Unregister NSGo Bridge Blender properties, operators, and N-panel UI."""
    from . import panels

    panels.unregister()
