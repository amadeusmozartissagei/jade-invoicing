import { plain } from "@/lib/format"
import { countries, foodRate, dateIn, scenarios, type Country, type Scenario } from "@/lib/scenarios"
import { fileOnGitHub, texts, type Lang, type Text } from "@/lib/text"
import { Start } from "./start"
import { Strokes } from "./strokes"

const all = [true, true, true, true, true]

export function Landing({ lang }: { lang: Lang }) {
  const t = texts[lang]
  return (
    <>
      <section className="hero">
        <div className="hero-words">
          <h1>{t.hero.title}</h1>
          <p className="lead">{t.hero.lead}</p>
          <p className="hero-action">
            <a className="button" href="#choose">
              {t.hero.choose}
            </a>
            <span>{t.hero.aside}</span>
          </p>
        </div>
        <div className="chart">
          <div className="cell">
            <Strokes written={all} numbered label={t.hero.chart} />
          </div>
          <ol>
            {t.strokes.map(({ name, what }) => (
              <li key={name}>
                <strong>{name}</strong>
                <span>{what}</span>
              </li>
            ))}
          </ol>
        </div>
      </section>

      <section className="picker" id="choose" aria-labelledby="choose-title">
        <header>
          <h2 id="choose-title">{t.picker.title}</h2>
          <p>{t.picker.lead}</p>
        </header>
        <div className="book">
          <Page country="de" lang={lang} />
          <Page country="jp" lang={lang} />
        </div>
      </section>

      <section className="checks" aria-labelledby="checks-title">
        <h2 id="checks-title">{t.checks.title}</h2>
        <ul>
          {t.checks.rows.map(({ claim, link, href }) => (
            <li key={href}>
              <a href={fileOnGitHub(href)}>{link}</a>
              <span>{claim}</span>
            </li>
          ))}
        </ul>
      </section>
    </>
  )
}

/** The rows that a scenario takes on a page of the book, so both pages line up. */
const rows = [5, 2]

function Page({ country, lang }: { country: Country; lang: Lang }) {
  const t = texts[lang]
  return (
    <section className="page" aria-labelledby={`page-${country}`}>
      <header>
        <h3 id={`page-${country}`}>{t.picker.countries[country]}</h3>
        <p>{t.picker.sellers[country]}</p>
      </header>
      {Object.values(scenarios)
        .filter((s) => s.country === country)
        .map((s, i) => (
          <Entry key={s.id} scenario={s} rows={rows[i] ?? 0} lang={lang} t={t} />
        ))}
    </section>
  )
}

function Entry({ scenario, rows, lang, t }: { scenario: Scenario; rows: number; lang: Lang; t: Text }) {
  const { country } = scenario
  const { title, what, gloss } = t.scenarios[scenario.id]
  const { columns } = t.picker
  const today = dateIn(countries[country].timeZone, new Date())
  return (
    <article className="entry" aria-labelledby={scenario.id}>
      <h4 id={scenario.id}>{title}</h4>
      <p>{what}</p>
      <table className="ledger">
        <thead>
          <tr>
            <th scope="col">{columns.item}</th>
            <th scope="col">{columns.quantity}</th>
            <th scope="col">{columns.rate}</th>
            <th scope="col">{columns.net}</th>
          </tr>
        </thead>
        <tbody>
          {scenario.lines.map((line, i) => (
            <tr key={line.name}>
              <td>
                <span lang={country === "de" ? "de" : "ja"}>{line.name}</span>
                {gloss[i] && <small>{gloss[i]}</small>}
              </td>
              <td>
                {line.quantity.replace(".", country === "de" ? "," : ".")} × {plain(line.unit_price, country)}
              </td>
              <td>{line.food ? foodRate(today) : line.tax_rate}%</td>
              <td>{plain(String(Number(line.quantity) * Number(line.unit_price)), country)}</td>
            </tr>
          ))}
          {Array.from({ length: Math.max(0, rows - scenario.lines.length) }, (_, i) => (
            <tr key={i} className="blank" aria-hidden="true">
              <td />
              <td />
              <td />
              <td />
            </tr>
          ))}
        </tbody>
      </table>
      <Start scenario={scenario.id} lang={lang} describedBy={scenario.id} />
    </article>
  )
}
