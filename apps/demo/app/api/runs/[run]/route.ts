import { fail, guarded, ok } from "@/lib/http"
import { loadRun } from "@/lib/runs"

export async function GET(_: Request, { params }: RouteContext<"/api/runs/[run]">) {
  const { run: id } = await params
  return guarded(async () => {
    const run = await loadRun(id)
    return run ? ok(run) : fail(404, { error: "not_found" })
  })
}
