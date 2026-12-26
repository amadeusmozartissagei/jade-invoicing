"use client"
import { useEffect, useRef, type ReactNode } from "react"

const jsonTokens = /("(?:\\.|[^"\\])*")(\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?/g
const xmlTokens = /(<\/?)([\w:]+)([^>]*)(>)/g

interface Props {
  value: unknown
  label: string
  /** Names of fields that this step is about. They get a mark. */
  focus?: readonly string[]
}

/** JSON as the API sent it, with colours. */
export function Json({ value, label, focus = [] }: Props) {
  const text = JSON.stringify(value, null, 2)
  const out: ReactNode[] = []
  let last = 0
  for (const match of text.matchAll(jsonTokens)) {
    const [whole, string, colon] = match
    out.push(text.slice(last, match.index))
    const key = string !== undefined && colon !== undefined
    const field = string?.slice(1, -1)
    const marked = key && field !== undefined && focus.includes(field)
    out.push(
      <span key={match.index} className={marked ? "k marked" : key ? "k" : string !== undefined ? "s" : "n"} data-field={marked ? field : undefined}>
        {string ?? whole}
      </span>,
      colon ?? "",
    )
    last = match.index + whole.length
  }
  out.push(text.slice(last))
  return (
    <Scroll label={label} to={focus[0]}>
      {out}
    </Scroll>
  )
}

/** XML as it is in the file, with colours. */
export function Xml({ text, label }: { text: string; label: string }) {
  const out: ReactNode[] = []
  let last = 0
  for (const match of text.matchAll(xmlTokens)) {
    const [whole, open, name, attributes, close] = match
    out.push(<span key={`t${match.index}`} className="s">{text.slice(last, match.index)}</span>)
    out.push(
      <span key={match.index} className="n">
        {open}
        <span className="k">{name}</span>
        {attributes}
        {close}
      </span>,
    )
    last = match.index + whole.length
  }
  out.push(text.slice(last))
  return <Scroll label={label}>{out}</Scroll>
}

/** Long lines and long answers scroll, also with the keyboard. It starts at the field that matters most. */
function Scroll({ label, to, children }: { label: string; to?: string; children: ReactNode }) {
  const pre = useRef<HTMLPreElement>(null)
  useEffect(() => {
    const target = to && pre.current?.querySelector<HTMLElement>(`[data-field="${to}"]`)
    if (pre.current && target) pre.current.scrollTop = target.offsetTop - pre.current.clientHeight / 3
  }, [to])
  return (
    <pre ref={pre} tabIndex={0} role="region" aria-label={label}>
      <code>{children}</code>
    </pre>
  )
}
