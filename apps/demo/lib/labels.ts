// The words on the preview of a document. They are those of the PDF
// (apps/api/internal/invoicepdf/view.go), so both read the same.
import type { Country } from "./scenarios.ts"

export interface Labels {
  lang: "de" | "ja"
  title: { invoice: string; credit_note: string }
  draft: string
  number: string
  issueDate: string
  supplyDate: string
  returnDate: string
  dueDate: string
  preceding: string
  seller: string
  buyer: string
  registration: string
  columns: { item: string; quantity: string; price: string; rate: string; net: string }
  taxRate: string
  taxable: string
  tax: string
  netTotal: string
  grossTotal: string
  currency: string
  /** Under a document with items at the reduced rate. */
  reduced?: string
  stamp: { issued: string; voided: string }
}

export const labels: Record<Country, Labels> = {
  de: {
    lang: "de",
    title: { invoice: "Rechnung", credit_note: "Rechnungskorrektur" },
    draft: "Entwurf",
    number: "Rechnungsnummer",
    issueDate: "Rechnungsdatum",
    supplyDate: "Leistungsdatum",
    returnDate: "Leistungsdatum",
    dueDate: "Fällig am",
    preceding: "Bezieht sich auf Rechnung",
    seller: "Rechnungssteller",
    buyer: "Rechnungsempfänger",
    registration: "USt-IdNr.",
    columns: { item: "Bezeichnung", quantity: "Menge", price: "Einzelpreis", rate: "USt", net: "Betrag" },
    taxRate: "USt-Satz",
    taxable: "Nettobetrag",
    tax: "USt-Betrag",
    netTotal: "Summe netto",
    grossTotal: "Gesamtbetrag",
    currency: " EUR",
    stamp: { issued: "Ausgestellt", voided: "Storniert" },
  },
  jp: {
    lang: "ja",
    title: { invoice: "適格請求書", credit_note: "適格返還請求書" },
    draft: "下書き",
    number: "請求書番号",
    issueDate: "発行日",
    supplyDate: "取引年月日",
    returnDate: "返還等の年月日",
    dueDate: "お支払期限",
    preceding: "対象の請求書",
    seller: "発行者",
    buyer: "御中",
    registration: "登録番号",
    columns: { item: "品目", quantity: "数量", price: "単価", rate: "税率", net: "金額" },
    taxRate: "税率区分",
    taxable: "対象額",
    tax: "消費税額",
    netTotal: "小計（税抜）",
    grossTotal: "合計（税込）",
    currency: "円",
    reduced: "※は軽減税率対象",
    stamp: { issued: "見本茶舗", voided: "返品済" },
  },
}
