// Package spatial finds the 2D objects near an area or inside a view without testing every one, built on NSGo's public core types and the game sprite package:
//
//   - Broad-phase indices ([Hash], [Quadtree], and [DynamicBVH]) for O(k) area, point, circle, nearest, ray, segment, convex-polygon, and collision-pair queries, allocation-free once warm.
//   - Viewport culling helpers ([Intersects], [SpriteBounds], [CullSprites], [CullBatch], [BatchCuller] and generic [Cull]) to skip off-screen work.
package spatial
