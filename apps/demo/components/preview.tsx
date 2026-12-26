import { documentDate, plain } from "@/lib/format"
import { labels } from "@/lib/labels"
import type { Invoice } from "@/lib/run"
import { countries, type Scenario } from "@/lib/scenarios"

/** A document from the API's JSON, with the words and the order of the PDF. */
export function Preview({ document: d, original, scenario }: { document: Invoice; original?: Invoice; scenario: Scenario }) {
  const { country } = scenario
  const l = labels[country]
  const { seller } = countries[country]
  const { buyer } = scenario
  const credit = d.document_type === "credit_note"
  const reduced = (rate: string) => (country === "jp" && Number(rate) < 10 ? "※" : "")
  const percent = (rate: string) => (country === "de" ? `${rate} %` : `${rate}%`)
  const amount = (value: string) => plain(value, country) + l.currency
  const place = (p: { post_code?: string | null; city?: string | null; address_line1?: string | null }) =>
    country === "de" ? [p.address_line1, `${p.post_code} ${p.city}`] : [`〒${p.post_code}`, `${p.city}${p.address_line1}`]

  const facts: [string, string][] = [
    [l.number, d.number ?? l.draft],
    ...(d.issue_date ? [[l.issueDate, documentDate(d.issue_date, country)] as [string, string]] : []),
    ...(d.supply_date ? [[credit ? l.returnDate : l.supplyDate, documentDate(d.supply_date, country)] as [string, string]] : []),
    ...(d.due_date ? [[l.dueDate, documentDate(d.due_date, country)] as [string, string]] : []),
    ...(original?.number ? [[l.preceding, original.number] as [string, string]] : []),
  ]

  return (
    <div className={`paper ${country}`} lang={l.lang}>
      <p className="paper-title">{l.title[credit ? "credit_note" : "invoice"]}</p>
      <div className="paper-head">
        <address>
          {country === "de" && <small>{l.buyer}</small>}
          <b>
            {buyer.name}
            {country === "jp" && ` ${l.buyer}`}
          </b>
          {place(buyer).map((line) => (
            <span key={line}>{line}</span>
          ))}
        </address>
        <dl>
          {facts.map(([name, value]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      </div>
      <address className="paper-seller">
        <small>{l.seller}</small>
        <b>{seller.legal_name}</b>
        {place(seller).map((line) => (
          <span key={line}>{line}</span>
        ))}
        <span>
          {l.registration} {seller.vat_id ?? seller.jp_registration_number}
        </span>
        {d.status !== "draft" && !credit && <Stamp country={country} date={d.issue_date} />}
      </address>
      <table>
        <thead>
          <tr>
            <th scope="col">{l.columns.item}</th>
            <th scope="col">{l.columns.quantity}</th>
            <th scope="col">{l.columns.price}</th>
            <th scope="col">{l.columns.rate}</th>
            <th scope="col">{l.columns.net}</th>
          </tr>
        </thead>
        <tbody>
          {d.lines.map((line) => (
            <tr key={line.position}>
              <td>
                {line.name}
                {reduced(line.tax_rate)}
              </td>
              <td>{line.quantity.replace(".", country === "de" ? "," : ".")}</td>
              <td>{plain(line.unit_price, country)}</td>
              <td>{percent(line.tax_rate)}</td>
              <td>{plain(line.line_net_amount, country)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <table className="paper-tax">
        <thead>
          <tr>
            <th scope="col">{l.taxRate}</th>
            <th scope="col">{l.taxable}</th>
            <th scope="col">{l.tax}</th>
          </tr>
        </thead>
        <tbody>
          {d.tax_breakdown.map((tax) => (
            <tr key={tax.tax_rate}>
              <td>
                {percent(tax.tax_rate)}
                {reduced(tax.tax_rate)}
              </td>
              <td>{amount(tax.taxable_amount)}</td>
              <td>{amount(tax.tax_amount)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <dl className="paper-total">
        <div>
          <dt>{l.netTotal}</dt>
          <dd>{amount(d.tax_exclusive_total)}</dd>
        </div>
        <div>
          <dt>{l.grossTotal}</dt>
          <dd>{amount(d.tax_inclusive_total)}</dd>
        </div>
      </dl>
      {l.reduced && d.lines.some((line) => reduced(line.tax_rate)) && <p className="paper-note">{l.reduced}</p>}
      {d.status === "voided" && <p className="paper-void">{l.stamp.voided}</p>}
    </div>
  )
}

/** A company seal for Japan, a dated office stamp for Germany. */
function Stamp({ country, date }: { country: Scenario["country"]; date: string | null }) {
  const { issued } = labels[country].stamp
  if (country === "de") {
    return (
      <span className="stamp" aria-hidden="true">
        {issued}
        <b>{date && documentDate(date, country)}</b>
      </span>
    )
  }
  return (
    <span className="seal" aria-hidden="true">
      <span>{issued.slice(0, 2)}</span>
      <span>{issued.slice(2)}</span>
    </span>
  )
}
