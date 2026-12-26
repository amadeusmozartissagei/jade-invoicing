import { fail, fromElsewhere, guarded, ok } from "@/lib/http"
import { visitorOf } from "@/lib/limits"
import { latestFinished, startRun } from "@/lib/runs"
import { scenarioOf } from "@/lib/scenarios"

/** Starts a run. The only input is the name of a scenario. */
export async function POST(request: Request) {
  if (fromElsewhere(request)) return fail(403, { error: "forbidden" })
  const scenario = scenarioOf(new URL(request.url).searchParams.get("scenario"))
  if (!scenario) return fail(404, { error: "not_found" })
  return guarded(async () => {
    const run = await startRun(scenario, visitorOf(request.headers), new Date())
    return run ? ok({ run }, 201) : fail(429, { error: "limit", latest: await latestFinished(scenario) })
  })
}
