import { fail, fromElsewhere, guarded, ok } from "@/lib/http"
import { advance } from "@/lib/runs"

/** Issues or voids the invoice of a run. */
export async function POST(request: Request, { params }: RouteContext<"/api/runs/[run]/[step]">) {
  if (fromElsewhere(request)) return fail(403, { error: "forbidden" })
  const { run: id, step } = await params
  if (step !== "issue" && step !== "void") return fail(404, { error: "not_found" })
  return guarded(async () => {
    const run = await advance(id, step)
    if (run === "refused") return fail(409, { error: "refused" })
    return run ? ok(run) : fail(404, { error: "not_found" })
  })
}
