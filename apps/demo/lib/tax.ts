// Only for the comparison on the page. The amounts on every document are the
// API's; nothing here is sent or stored.
import type { components } from "./openapi.gen.ts"

type Invoice = components["schemas"]["Invoice"]
type Rounding = "down" | "up" | "half_up"

/**
 * The tax in yen that a Japanese invoice would have if it were rounded on
 * every line, which is not allowed [NTA-QA-57]. Integers only: a net amount
 * is whole yen and a rate a whole percentage.
 */
export function taxPerLine(lines: Pick<Invoice["lines"][number], "line_net_amount" | "tax_rate">[], rounding: Rounding): number {
  return lines.reduce((sum, l) => sum + round(Number(l.line_net_amount) * Number(l.tax_rate), rounding), 0)
}

/** hundredths / 100, rounded to a whole number. */
function round(hundredths: number, rounding: Rounding): number {
  const rest = hundredths % 100
  const down = (hundredths - rest) / 100
  if (rounding === "up") return rest > 0 ? down + 1 : down
  return rounding === "half_up" && rest >= 50 ? down + 1 : down
}
