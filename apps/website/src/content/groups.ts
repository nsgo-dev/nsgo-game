// The docs' sidebar groups, shared by the docs pages (components/DocView.tsx) and the build's llms.txt (plugins/llms.ts), so both list the pages the same way.

export type GroupKey = 'guides' | 'tutorial' | 'comingFrom' | 'core2d' | 'extended2d' | 'multiplayerModding' | 'threeD' | 'other'

const SIDEBAR_GROUPS: readonly { key: Exclude<GroupKey, 'other'>; slugs: readonly string[] }[] = [
  {
    key: 'guides',
    slugs: [
      'index',
      'getting-started',
      'troubleshooting',
      'teaching-and-jams',
      'templates',
      'genres',
      'template-puzzle2d',
      'template-rhythm',
      'template-shmup2d',
      'template-survivors2d',
      'template-visualnovel',
      'template-platformer2d',
      'template-metroidvania2d',
      'template-rpg2d',
      'template-roguelike2d',
      'template-towerdefense2d',
      'template-fighting2d',
      'template-cards2d',
      'template-coop2d',
      'template-farm2d',
      'template-idle',
      'template-league2d',
      'template-match3',
      'template-merge2d',
      'template-physics2d',
      'template-shell2d',
      'template-rts2d',
      'template-tap2d',
      'template-versus2d',
      'template-action3d',
      'template-fps3d',
      'template-racing3d',
      'project',
      'formats',
      'schemas',
      'editor',
      'playground',
      'packages',
      'stability',
      'releasing',
      'errors',
      'platforms',
      'shipping',
      'steam',
      'shipping-china',
      'accessibility-guide',
      'cli',
      'cli-reference',
      'library',
      'plugins',
      'placeholder',
      'agent-skill',
      'agent-eval',
      'small-downloads',
      'performance',
      'package-size-budgets',
      'gc-and-allocations',
      'determinism',
      'playtest',
      'statedump',
      'gametest',
      'softraster',
      'testing',
    ],
  },
  {
    key: 'tutorial',
    slugs: [
      'tutorial',
      'tutorial-01-empty-project',
      'tutorial-02-game-loop',
      'tutorial-03-input',
      'tutorial-04-sprites',
      'tutorial-05-rules',
      'tutorial-06-screens',
      'tutorial-07-sound',
      'tutorial-08-save',
      'tutorial-09-ship',
    ],
  },
  { key: 'comingFrom', slugs: ['from-godot', 'from-ebitengine', 'from-unity', 'from-unreal', 'from-gamemaker', 'from-construct', 'from-rpgmaker'] },
  {
    key: 'core2d',
    slugs: [
      'loop',
      'sprite',
      'sound',
      'input',
      'tilemap',
      'tileshape',
      'scene',
      'physics',
      'physics2d-rigid',
      'screen',
      'assets',
      'resources',
      'entities',
      'text',
      'particles',
      'save',
      'gamedebug',
      'mcp',
      'flow',
      'dialogue',
      'tween',
      'animclip',
      'skeletal',
      'ai',
      'pathfind',
      'navbake',
      'procgen',
      'replay',
      'cutscene',
      'undo',
    ],
  },
  {
    key: 'extended2d',
    slugs: [
      'math2d',
      'gameui',
      'lights2d',
      'quality',
      'postfx',
      'pixelfx',
      'worldmap',
      'rooms',
      'fog',
      'a11y',
      'l10n',
      'mempool',
      'spatial',
      'datatable',
      'stats',
      'platformer',
      'inventory',
      'ability',
      'cues',
      'quest',
      'loot',
      'battle',
      'cards',
      'bullets',
      'fighting',
      'framedata',
      'rts',
      'rhythm',
      'idle',
      'gametime',
      'vn',
    ],
  },
  {
    key: 'multiplayerModding',
    slugs: ['netplay', 'netplay-wire', 'lan', 'gameserver', 'accounts', 'cloudsave', 'leaderboard', 'leaderboard-selfhost', 'admin', 'achievements', 'presence', 'steam-stats', 'steamworks', 'liveops', 'modding', 'modding-for-players'],
  },
  {
    key: 'threeD',
    slugs: ['3d-models-blender', 'math3d', 'scene3d', 'render3d', 'scenemodel', 'anim3d', 'physics3d', 'vehicle3d', 'world3d', 'pathfind3d', 'navbake3d', 'voxel'],
  },
]

// groupDocs sorts pages into the sidebar's groups, each in the group's order, and puts every page no group names in "other", in the order given; a group with no pages is left out.
export function groupDocs<T extends { slug: string }>(pages: readonly T[]): { key: GroupKey; items: T[] }[] {
  const bySlug = new Map(pages.map((p) => [p.slug, p]))
  const assigned = new Set<string>()
  const groups: { key: GroupKey; items: T[] }[] = []

  for (const spec of SIDEBAR_GROUPS) {
    const items: T[] = []
    for (const slug of spec.slugs) {
      const page = bySlug.get(slug)
      if (page) {
        items.push(page)
        assigned.add(slug)
      }
    }
    if (items.length > 0) groups.push({ key: spec.key, items })
  }

  const remaining = pages.filter((p) => !assigned.has(p.slug))
  if (remaining.length > 0) groups.push({ key: 'other', items: remaining })
  return groups
}
