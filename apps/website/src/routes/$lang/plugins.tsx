import { createFileRoute } from '@tanstack/react-router'
import { routeLang } from '../../i18n'
import { Plugins, pluginsHead } from '../../pages/Plugins'

export const Route = createFileRoute('/$lang/plugins')({
  head: ({ params }) => pluginsHead(routeLang(params.lang)),
  component: Plugins,
})
