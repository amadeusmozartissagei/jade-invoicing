import { fail, guarded } from "@/lib/http"
import { openFile } from "@/lib/runs"

/**
 * Hands out a file of a run. An archived file never changes, so Vercel's CDN
 * may keep it, and a second visitor costs no function time.
 */
export async function GET(request: Request, { params }: RouteContext<"/api/runs/[run]/files/[document]/[kind]">) {
  const { run: id, document, kind } = await params
  if (document !== "invoice" && document !== "credit-note") return fail(404, { error: "not_found" })
  return guarded(async () => {
    const file = await openFile(id, document, kind)
    if (!file) return fail(404, { error: "not_found" })
    const disposition = new URL(request.url).searchParams.has("download") ? "attachment" : "inline"
    return new Response(file.body, {
      headers: {
        "Content-Type": file.type,
        "Content-Disposition": `${disposition}; filename="${file.name}"`,
        "Cache-Control": "public, max-age=3600",
        "Vercel-CDN-Cache-Control": "public, max-age=2592000",
      },
    })
  })
}
