import { createFileRoute } from '@tanstack/react-router'

import { MySiteWorkspacePage } from '@/features/my-site'

export const Route = createFileRoute('/_authenticated/my-site/')({
  component: MySiteWorkspacePage,
})
