import { createFileRoute } from '@tanstack/react-router'
import { Plugins, pluginsHead } from '../pages/Plugins'

export const Route = createFileRoute('/plugins')({
  head: () => pluginsHead('en'),
  component: Plugins,
})
