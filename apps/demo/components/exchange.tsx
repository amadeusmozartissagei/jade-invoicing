import type { Exchange } from "@/lib/api"
import { texts, type Lang } from "@/lib/text"
import type { Hook } from "@/lib/webhooks"
import { Json } from "./code"

interface Props {
  exchange: Exchange
  lang: Lang
  open: boolean
  onToggle: (open: boolean) => void
  focus?: readonly string[]
}

/** One request to the API and its answer. */
export function ExchangeView({ exchange: x, lang, open, onToggle, focus }: Props) {
  const t = texts[lang].exchange
  return (
    <details className="exchange" open={open} onToggle={(e) => onToggle(e.currentTarget.open)}>
      <summary>
        <Line method={x.method} path={x.path} />
        <Status status={x.status} />
        <span className="ms">
          {x.ms} {t.ms}
        </span>
      </summary>
      <div className="wire">
        <h4>{t.request}</h4>
        <p className="full-path">
          {x.method} {x.path}
        </p>
        <Headers of={{ Authorization: `Bearer … (${t.key})`, ...x.requestHeaders }} />
        {x.requestBody !== null && <Json value={x.requestBody} label={t.request} />}
        <h4>{t.response}</h4>
        <Headers of={x.responseHeaders} />
        <Json value={x.body} label={t.response} focus={focus} />
      </div>
    </details>
  )
}

/** An event as it arrived at this site. */
export function HookView({ hook, country, lang, open, onToggle }: { hook: Hook; country: string; lang: Lang; open: boolean; onToggle: (open: boolean) => void }) {
  const t = texts[lang]
  return (
    <details className="exchange" open={open} onToggle={(e) => onToggle(e.currentTarget.open)}>
      <summary>
        <Line method="POST" path={`/api/webhooks/${country}`} />
        <Status status={204} />
        <span className="ms">{t.run.hookChecked}</span>
      </summary>
      <div className="wire">
        <h4>{t.exchange.received}</h4>
        <Headers of={{ "webhook-id": hook.id, "webhook-timestamp": hook.timestamp, "webhook-signature": hook.signature }} />
        <Json value={hook.event} label={t.exchange.received} focus={["type"]} />
      </div>
    </details>
  )
}

/** The ID is cut short, and left out on a phone, so that the end of the path stays in view. */
function Line({ method, path }: { method: string; path: string }) {
  const [before, id, after] = path.split(/([0-9a-f]{8})-[0-9a-f-]{27}/)
  return (
    <code className="line">
      <b>{method}</b> {before}
      {id && (
        <>
          <span className="id">{id}</span>…{after}
        </>
      )}
    </code>
  )
}

function Status({ status }: { status: number }) {
  return <span className={status < 400 ? "status" : "status bad"}>{status}</span>
}

function Headers({ of }: { of: Record<string, string> }) {
  return (
    <dl>
      {Object.entries(of).map(([name, value]) => (
        <div key={name}>
          <dt>{name}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  )
}
