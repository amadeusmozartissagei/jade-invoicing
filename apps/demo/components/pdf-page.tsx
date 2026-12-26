"use client"
import { useEffect, useRef, useState } from "react"
import { ask } from "@/lib/ask"
import type { Text } from "@/lib/text"

interface Props {
  url: string
  name: string
  sha256?: string
  t: Text
}

/** Draws the first page of a PDF. pdf.js is loaded when it is needed first. */
export function PdfPage({ url, name, sha256, t }: Props) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const [state, setState] = useState<"loading" | "shown" | "failed">("loading")
  const [digest, setDigest] = useState<string>()

  useEffect(() => {
    let stale = false
    let release = () => {}
    async function draw() {
      const [pdfjs, response] = await Promise.all([import("pdfjs-dist"), ask(url)])
      if (!response.ok) throw new Error(`status ${response.status}`)
      const data = await response.arrayBuffer()
      const hash = await crypto.subtle.digest("SHA-256", data)
      pdfjs.GlobalWorkerOptions.workerSrc = new URL("pdfjs-dist/build/pdf.worker.min.mjs", import.meta.url).toString()
      const task = pdfjs.getDocument({ data })
      release = () => void task.destroy()
      const page = await (await task.promise).getPage(1)
      if (stale || !canvas.current) return
      // One canvas pixel for each pixel of the screen: anything else blurs small type.
      const width = Math.min(canvas.current.clientWidth * devicePixelRatio, 2000)
      const viewport = page.getViewport({ scale: width / page.getViewport({ scale: 1 }).width })
      canvas.current.width = viewport.width
      canvas.current.height = viewport.height
      await page.render({ canvas: canvas.current, viewport }).promise
      if (stale) return
      setDigest([...new Uint8Array(hash)].map((b) => b.toString(16).padStart(2, "0")).join(""))
      setState("shown")
    }
    draw().catch((error: unknown) => {
      if (stale) return
      console.error(error)
      setState("failed")
    })
    return () => {
      stale = true
      release()
    }
  }, [url])

  return (
    <div className="pdf" aria-busy={state === "loading"}>
      <canvas ref={canvas} role="img" aria-label={t.sheet.page(name)} hidden={state === "failed"} />
      {state !== "shown" && <p className="pdf-note">{t.sheet[state]}</p>}
      <p className="pdf-foot">
        <a href={url} target="_blank" rel="noreferrer">
          {t.sheet.open}
        </a>
        {digest && digest === sha256 && <span className="digest">{t.sheet.digest}</span>}
      </p>
    </div>
  )
}
