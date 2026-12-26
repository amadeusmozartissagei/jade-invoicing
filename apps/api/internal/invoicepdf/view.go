package invoicepdf

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// view is the JSON the template reads. Every string is final: the template
// only lays it out, so all wording and formatting stay in Go.
type view struct {
	Lang      string     `json:"lang"`
	Title     string     `json:"title"`
	Seller    partyView  `json:"seller"`
	Buyer     partyView  `json:"buyer"`
	Meta      []pair     `json:"meta"`
	Columns   []string   `json:"columns"`
	Lines     []lineView `json:"lines"`
	TaxHeader []string   `json:"tax_header"`
	Taxes     [][]string `json:"taxes"`
	Totals    []total    `json:"totals"`
	Notes     []string   `json:"notes"`
}

type partyView struct {
	Heading string   `json:"heading"`
	Lines   []string `json:"lines"`
}

type pair struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// total is one row of the totals. Payable marks what the buyer has to pay,
// which the template sets in bold.
type total struct {
	pair
	Payable bool `json:"payable"`
}

type lineView struct {
	Pos         string `json:"pos"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Quantity    string `json:"quantity"`
	UnitPrice   string `json:"unit_price"`
	TaxRate     string `json:"tax_rate"`
	Net         string `json:"net"`
}

// locale holds the words and formats of one jurisdiction.
type locale struct {
	lang              string
	titles            map[string]string
	seller, buyer     string
	number, issueDate string
	supplyDate        string
	supplyPeriod      string
	// On a credit note, Japan names the supply date the date of the return
	// and adds the original transaction's date (NTA, return invoice).
	returnDate, originalDate string
	dueDate                  string
	buyerRef, orderRef       string
	preceding                string
	vatID, taxNumber         string
	jpRegistration           string
	columns                  []string
	taxHeader                []string
	netTotal, taxTotal       string
	grossTotal               string
	prepaid, amountDue       string
	paymentTerms             string
	bank                     string
	thousands, decimals      string
	date                     func(time.Time) string
	rate                     func(decimal.Decimal) string
	money                    func(l locale, d decimal.Decimal, minor int32, currency string) string
	units                    map[string]string
	// untaxed holds the categories without VAT that the jurisdiction has.
	untaxed map[string]untaxedCategory
}

// untaxedCategory is how a page names a VAT category without VAT.
type untaxedCategory struct {
	line string // in place of the rate, on the line
	row  string // in place of the rate, in the table of taxes
	note string // before the reason, in the note
}

// Titles follow from the document type alone (ADR 0017, P4). "Gutschrift"
// is never used: in German VAT law it means self-billing.
var locales = map[string]locale{
	"DE": {
		lang: "de",
		titles: map[string]string{ //nolint:gosec // G101: document titles, not credentials
			"invoice": "Rechnung", "credit_note": "Rechnungskorrektur", "corrected_invoice": "Rechnungsberichtigung",
		},
		seller: "Rechnungssteller", buyer: "Rechnungsempfänger",
		number: "Rechnungsnummer", issueDate: "Rechnungsdatum",
		supplyDate: "Leistungsdatum", supplyPeriod: "Leistungszeitraum", dueDate: "Fällig am",
		buyerRef: "Ihre Referenz", orderRef: "Bestellnummer",
		preceding: "Bezieht sich auf Rechnung",
		vatID:     "USt-IdNr.", taxNumber: "Steuernummer",
		columns:   []string{"Pos.", "Bezeichnung", "Menge", "Einzelpreis", "USt", "Betrag"},
		taxHeader: []string{"USt-Satz", "Nettobetrag", "USt-Betrag"},
		netTotal:  "Summe netto", taxTotal: "Umsatzsteuer", grossTotal: "Gesamtbetrag",
		prepaid: "Bereits gezahlt", amountDue: "Zahlbetrag",
		paymentTerms: "Zahlungsbedingungen", bank: "Bankverbindung",
		thousands: ".", decimals: ",",
		date: func(t time.Time) string { return t.Format("02.01.2006") },
		rate: func(r decimal.Decimal) string { return strings.ReplaceAll(r.String(), ".", ",") + " %" },
		money: func(l locale, d decimal.Decimal, minor int32, currency string) string {
			return l.amount(d, minor) + " " + currency
		},
		units: map[string]string{
			"C62": "Stk.", "H87": "Stk.", "HUR": "Std.", "DAY": "Tag(e)", "MON": "Monat(e)",
			"KGM": "kg", "MTR": "m", "LTR": "l", "MIN": "Min.",
		},
		untaxed: map[string]untaxedCategory{
			"AE": {line: "§ 13b", row: "§ 13b UStG", note: "§ 13b UStG: "},
			"E":  {line: "steuerfrei", row: "steuerfrei"},
		},
	},
	"JP": {
		lang: "ja",
		titles: map[string]string{ //nolint:gosec // G101: document titles, not credentials
			"invoice": "適格請求書", "credit_note": "適格返還請求書", "corrected_invoice": "修正した適格請求書",
		},
		seller: "発行者", buyer: "御中",
		number: "請求書番号", issueDate: "発行日",
		supplyDate: "取引年月日", supplyPeriod: "取引期間", dueDate: "お支払期限",
		returnDate: "返還等の年月日", originalDate: "元の取引年月日",
		buyerRef: "貴社参照番号", orderRef: "注文番号",
		preceding:      "対象の請求書",
		jpRegistration: "登録番号", vatID: "VAT ID", taxNumber: "税番号",
		columns:   []string{"No.", "品目", "数量", "単価", "税率", "金額"},
		taxHeader: []string{"税率区分", "対象額", "消費税額"},
		netTotal:  "小計（税抜）", taxTotal: "消費税", grossTotal: "合計（税込）",
		prepaid: "前受金", amountDue: "ご請求金額",
		paymentTerms: "お支払条件", bank: "お振込先",
		thousands: ",", decimals: ".",
		date: func(t time.Time) string { return fmt.Sprintf("%d年%d月%d日", t.Year(), t.Month(), t.Day()) },
		rate: func(r decimal.Decimal) string { return r.String() + "%" },
		money: func(l locale, d decimal.Decimal, minor int32, currency string) string {
			if currency == "JPY" {
				return l.amount(d, minor) + "円"
			}
			return l.amount(d, minor) + " " + currency
		},
		units: map[string]string{
			"C62": "個", "H87": "個", "HUR": "時間", "DAY": "日", "MON": "か月",
			"KGM": "kg", "MTR": "m", "LTR": "L", "MIN": "分",
		},
	},
}

// reducedRates are Japan's reduced consumption tax rates: 8%, and 1% on food
// from April 2027 to March 2029. Lines taxed at them are marked on a qualified
// invoice (NTA required item 3).
var reducedRates = []decimal.Decimal{decimal.NewFromInt(8), decimal.NewFromInt(1)}

const reducedMark = "※"

// reducedMarks returns the mark of each reduced rate that lines use, in the
// order of reducedRates. One mark serves while there is one rate. When a
// document has both, for example a newspaper at 8% and food at 1%, each mark
// names its rate. The NTA would accept one mark for both [NTA-FOOD-QA 問2-2];
// two tell the reader which rate a marked line has (ADR 0024).
func (l locale) reducedMarks(lines []Line) (marks []string, of func(rate decimal.Decimal) string) {
	byRate := map[string]string{}
	for _, r := range reducedRates {
		if slices.ContainsFunc(lines, func(ln Line) bool { return ln.TaxRate.Equal(r) }) {
			byRate[r.String()] = reducedMark
			marks = append(marks, reducedMark)
		}
	}
	if len(marks) > 1 {
		for i, r := range reducedRates {
			marks[i] += l.rate(r)
			byRate[r.String()] = marks[i]
		}
	}
	return marks, func(rate decimal.Decimal) string { return byRate[rate.String()] }
}

func buildView(in Input) (view, error) {
	l, ok := locales[in.Jurisdiction]
	if !ok {
		return view{}, fmt.Errorf("invoicepdf: unknown jurisdiction %q", in.Jurisdiction)
	}
	title, ok := l.titles[in.DocumentType]
	if !ok {
		return view{}, fmt.Errorf("invoicepdf: unknown document type %q", in.DocumentType)
	}
	jp := in.Jurisdiction == "JP"
	money := func(d decimal.Decimal) string { return l.money(l, d, in.MinorUnits, in.Currency) }

	// Empty lists, not nil: the template iterates them, and nil would be
	// JSON null.
	v := view{
		Lang: l.lang, Title: title, Columns: l.columns, TaxHeader: l.taxHeader,
		Meta: []pair{}, Lines: []lineView{}, Taxes: [][]string{}, Totals: []total{}, Notes: []string{},
	}
	v.Seller = partyView{Heading: l.seller, Lines: l.partyLines(in.Seller, in.Jurisdiction, true)}
	v.Buyer = partyView{Lines: l.partyLines(in.Buyer, in.Jurisdiction, false)}
	if jp {
		// A Japanese document addresses the buyer as "<name> 御中".
		if len(v.Buyer.Lines) > 0 {
			v.Buyer.Lines[0] += " " + l.buyer
		}
	} else {
		v.Buyer.Heading = l.buyer
	}

	add := func(label, value string) { v.Meta = append(v.Meta, pair{label, value}) }
	add(l.number, in.Number)
	add(l.issueDate, l.date(in.IssueDate))
	returnInvoice := jp && in.DocumentType == "credit_note"
	dateLabel, periodLabel := l.supplyDate, l.supplyPeriod
	if returnInvoice {
		dateLabel, periodLabel = l.returnDate, l.returnDate
	}
	if s := l.dateOrPeriod(in.SupplyDate, in.SupplyPeriodStart, in.SupplyPeriodEnd); s != "" {
		label := dateLabel
		if in.SupplyDate == nil {
			label = periodLabel
		}
		add(label, s)
	}
	// A German document can state both, and its XML then does (ADR 0020).
	if s := l.dateOrPeriod(nil, in.SupplyPeriodStart, in.SupplyPeriodEnd); s != "" && in.SupplyDate != nil && !jp {
		add(periodLabel, s)
	}
	if returnInvoice && in.Preceding != nil {
		p := in.Preceding
		if s := l.dateOrPeriod(p.SupplyDate, p.SupplyPeriodStart, p.SupplyPeriodEnd); s != "" {
			add(l.originalDate, s)
		}
	}
	if in.Preceding != nil {
		ref := in.Preceding.Number + " vom " + l.date(in.Preceding.IssueDate)
		if jp {
			ref = in.Preceding.Number + "（" + l.date(in.Preceding.IssueDate) + "発行）"
		}
		add(l.preceding, ref)
	}
	if in.DueDate != nil {
		add(l.dueDate, l.date(*in.DueDate))
	}
	if s := deref(in.BuyerReference); s != "" && s != "-" {
		add(l.buyerRef, s)
	}
	if s := deref(in.OrderReference); s != "" {
		add(l.orderRef, s)
	}

	var marks []string
	markOf := func(decimal.Decimal) string { return "" }
	if jp {
		marks, markOf = l.reducedMarks(in.Lines)
	}
	for i, ln := range in.Lines {
		name := ln.Name
		if m := markOf(ln.TaxRate); m != "" {
			name += " " + m
		}
		desc := ln.Description
		if ln.PeriodStart != nil && ln.PeriodEnd != nil {
			p := l.date(*ln.PeriodStart) + " – " + l.date(*ln.PeriodEnd)
			if desc != "" {
				desc += "\n"
			}
			desc += p
		}
		rate := l.rate(ln.TaxRate)
		if !taxed(ln.TaxCategory) {
			c, ok := l.untaxed[ln.TaxCategory]
			if !ok {
				return view{}, fmt.Errorf("invoicepdf: unknown tax category %q", ln.TaxCategory)
			}
			rate = c.line
		}
		v.Lines = append(v.Lines, lineView{
			Pos:         strconv.Itoa(i + 1),
			Name:        name,
			Description: desc,
			Quantity:    l.quantity(ln.Quantity) + " " + l.unit(ln.UnitCode),
			UnitPrice:   l.unitPrice(ln, in.MinorUnits),
			TaxRate:     rate,
			Net:         l.amount(ln.NetAmount, in.MinorUnits),
		})
	}

	for _, b := range in.Breakdown {
		if !taxed(b.TaxCategory) {
			c, ok := l.untaxed[b.TaxCategory]
			if !ok {
				return view{}, fmt.Errorf("invoicepdf: unknown tax category %q", b.TaxCategory)
			}
			v.Taxes = append(v.Taxes, []string{c.row, money(b.TaxableAmount), "–"})
			v.Notes = append(v.Notes, c.note+b.ExemptionReason)
			continue
		}
		label := l.rate(b.TaxRate)
		if jp {
			label += "対象"
		}
		v.Taxes = append(v.Taxes, []string{label, money(b.TaxableAmount), money(b.TaxAmount)})
	}
	// Without any VAT there is no tax to break down, and the invoice must not
	// state one (§ 14a Abs. 5 UStG, § 34a UStDV): one sum and the note say it all.
	withTax := slices.ContainsFunc(in.Breakdown, func(b TaxSubtotal) bool { return taxed(b.TaxCategory) })
	if !withTax {
		v.Taxes = [][]string{}
	}

	addTotal := func(label string, d decimal.Decimal) {
		v.Totals = append(v.Totals, total{pair: pair{label, money(d)}})
	}
	if withTax {
		addTotal(l.netTotal, in.TaxExclusiveTotal)
		addTotal(l.taxTotal, in.TaxTotal)
	}
	addTotal(l.grossTotal, in.TaxInclusiveTotal)
	if in.PrepaidAmount.IsPositive() {
		addTotal(l.prepaid, in.PrepaidAmount)
		addTotal(l.amountDue, in.AmountDue)
	}
	v.Totals[len(v.Totals)-1].Payable = true

	if len(marks) > 0 {
		v.Notes = append(v.Notes, strings.Join(marks, "・")+"は軽減税率対象")
	}
	if s := deref(in.PaymentTerms); s != "" {
		v.Notes = append(v.Notes, l.paymentTerms+": "+s)
	}
	if bank := l.bankLine(in.Seller); bank != "" {
		v.Notes = append(v.Notes, bank)
	}
	if s := deref(in.Note); s != "" {
		v.Notes = append(v.Notes, s)
	}
	return v, nil
}

// taxed reports whether a line in the category has VAT.
func taxed(category string) bool { return category == "" || category == "S" }

func (l locale) partyLines(p Party, jurisdiction string, seller bool) []string {
	var out []string
	if p.Name != "" {
		out = append(out, p.Name)
	}
	if jurisdiction == "JP" {
		if p.PostCode != "" {
			out = append(out, "〒"+p.PostCode)
		}
		if addr := p.City + strings.Join(p.AddressLines, ""); addr != "" {
			out = append(out, addr)
		}
	} else {
		out = append(out, p.AddressLines...)
		if city := strings.TrimSpace(p.PostCode + " " + p.City); city != "" {
			out = append(out, city)
		}
	}
	if p.CountryCode != "" && p.CountryCode != jurisdiction {
		out = append(out, p.CountryCode)
	}
	if p.JpRegistrationNumber != "" {
		out = append(out, l.jpRegistration+": "+p.JpRegistrationNumber)
	}
	if p.VatID != "" {
		out = append(out, l.vatID+": "+p.VatID)
	}
	if seller && p.TaxNumber != "" {
		out = append(out, l.taxNumber+": "+p.TaxNumber)
	}
	return out
}

func (l locale) bankLine(p Party) string {
	var parts []string
	if p.AccountName != "" {
		parts = append(parts, p.AccountName)
	}
	if p.IBAN != "" {
		parts = append(parts, "IBAN "+p.IBAN)
	}
	if p.BIC != "" {
		parts = append(parts, "BIC "+p.BIC)
	}
	if len(parts) == 0 || p.IBAN == "" {
		return ""
	}
	return l.bank + ": " + strings.Join(parts, ", ")
}

func (l locale) dateOrPeriod(d, start, end *time.Time) string {
	switch {
	case d != nil:
		return l.date(*d)
	case start != nil && end != nil:
		return l.date(*start) + " – " + l.date(*end)
	}
	return ""
}

// unitPrice adds the base quantity when the price is not per one unit, so
// quantity × price = amount still reads correctly.
func (l locale) unitPrice(ln Line, minor int32) string {
	p := l.amount(ln.UnitPrice, minor)
	if ln.PriceBaseQuantity.IsZero() || ln.PriceBaseQuantity.Equal(decimal.NewFromInt(1)) {
		return p
	}
	return p + " / " + l.quantity(ln.PriceBaseQuantity) + " " + l.unit(ln.UnitCode)
}

func (l locale) unit(code string) string {
	if u, ok := l.units[code]; ok {
		return u
	}
	return code
}

// quantity prints a quantity without trailing zeros.
func (l locale) quantity(d decimal.Decimal) string { return l.amount(d, 0) }

// amount groups thousands and uses the locale's decimal mark. It prints at
// least minor decimals, and more when the value has more (a unit price may),
// so nothing is ever rounded here.
func (l locale) amount(d decimal.Decimal, minor int32) string {
	s := d.String()                                                  // no trailing zeros
	if _, frac, _ := strings.Cut(s, "."); int32(len(frac)) < minor { //nolint:gosec // G115: decimal places of an amount
		s = d.StringFixed(minor)
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteString(l.thousands)
		}
		b.WriteRune(c)
	}
	out := b.String()
	if frac != "" {
		out += l.decimals + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
