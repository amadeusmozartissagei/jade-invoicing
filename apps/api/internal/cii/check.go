package cii

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
)

// Defect is a field that keeps a document from becoming a valid file.
type Defect struct {
	Term string // the business term, such as "BT-41"
	Line int    // the index of the invoice line, or -1
	// Missing tells an absent value from a wrong one.
	Missing bool
}

// The code lists as the validator has them: ISO 3166-1 (BR-CL-14), and
// UN/ECE Recommendations 20 and 21 (BR-CL-23). Taken from the KoSIT
// configuration 2026-08-31, file EN16931-CII-validation.xsl.
var (
	//go:embed codes/countries.txt
	countryList string
	//go:embed codes/units.txt
	unitList string

	countries, units = set(countryList), set(unitList)
)

func set(list string) map[string]bool {
	out := map[string]bool{}
	for _, c := range strings.Fields(list) {
		out[c] = true
	}
	return out
}

// Check returns what the profile's rules would reject in doc, header first,
// then line by line. It covers the rules that data entered by a tenant can
// break. The rest holds by construction: dates and amounts come from our own
// columns, and the totals add up because the database checks them. The number,
// issue date, and totals are not looked at, so a draft can be checked too.
func Check(p Profile, doc Document) []Defect {
	var out []Defect
	add := func(term string, missing bool) { out = append(out, Defect{Term: term, Line: -1, Missing: missing}) }
	need := func(term, value string) bool {
		if text(value) == nil {
			add(term, true)
			return false
		}
		return true
	}
	country := func(term, code string) {
		if need(term, code) && !countries[strings.TrimSpace(code)] { // BR-CL-14
			add(term, false)
		}
	}
	vatID := func(term, id string) {
		// The first two letters are a country's, or EL for Greece (BR-CO-09).
		id = strings.TrimSpace(id)
		if id != "" && (len(id) < 2 || !countries[id[:2]] && id[:2] != "EL") {
			add(term, false)
		}
	}
	xr := p == XRechnung
	s, b := doc.Seller, doc.Buyer

	if xr {
		need("BT-10", doc.BuyerReference) // BR-DE-15
		if !skontoValid(paymentTerms(doc.PaymentTerms)) {
			add("BT-20", false)
		}
	}

	need("BT-27", s.Name)
	if text(s.VATID) == nil && text(s.TaxNumber) == nil {
		add("BT-31", true) // BR-S-02, BR-AE-02, BR-E-02
	}
	vatID("BT-31", s.VATID)
	if xr {
		need("BT-34", s.ElectronicAddress) // PEPPOL-EN16931-R020
		need("BT-37", s.City)              // BR-DE-3
		need("BT-38", s.PostCode)          // BR-DE-4
	}
	country("BT-40", s.CountryCode)
	if xr {
		need("BT-41", s.ContactName)  // BR-DE-5
		need("BT-42", s.ContactPhone) // BR-DE-6
		need("BT-43", s.ContactEmail) // BR-DE-7
		// BR-DE-1 wants payment instructions. The validator only warns about
		// a wrong IBAN (BR-DE-19), but nobody can pay to one.
		if doc.Type != CreditNote && need("BT-84", s.IBAN) && !ibanValid(compactIBAN(s.IBAN)) {
			add("BT-84", false)
		}
	}

	need("BT-44", b.Name)
	if text(b.VATID) == nil && text(b.LegalRegistrationID) == nil &&
		slices.ContainsFunc(doc.Lines, func(l Line) bool { return l.TaxCategory == "AE" }) {
		add("BT-48", true) // BR-AE-02: the buyer owes the VAT, so the file must identify it
	}
	vatID("BT-48", b.VATID)
	if xr {
		need("BT-49", b.ElectronicAddress) // PEPPOL-EN16931-R010
		need("BT-52", b.City)              // BR-DE-8
		need("BT-53", b.PostCode)          // BR-DE-9
	}
	country("BT-55", b.CountryCode)

	for i, l := range doc.Lines {
		if !units[l.UnitCode] {
			out = append(out, Defect{Term: "BT-130", Line: i})
		}
		// A line's period lies within the invoice's (PEPPOL-EN16931-R110, R111).
		if xr && doc.SupplyPeriodStart != nil && l.PeriodStart != nil && l.PeriodStart.Before(*doc.SupplyPeriodStart) {
			out = append(out, Defect{Term: "BT-134", Line: i})
		}
		if xr && doc.SupplyPeriodEnd != nil && l.PeriodEnd != nil && l.PeriodEnd.After(*doc.SupplyPeriodEnd) {
			out = append(out, Defect{Term: "BT-135", Line: i})
		}
		if text(l.Name) == nil { // BR-25
			out = append(out, Defect{Term: "BT-153", Line: i, Missing: true})
		}
	}
	return out
}

// BR-DE-18: every line that starts with # is a Skonto term in this form, and
// after the last #…# only a line break follows directly.
var (
	skontoLine = regexp.MustCompile(`^#SKONTO#TAGE=[0-9]+#PROZENT=[0-9]+\.[0-9]{2}(#BASISBETRAG=-?[0-9]+\.[0-9]{2})?#$`)
	hashes     = regexp.MustCompile(`#.+#`)
	lineBreak  = regexp.MustCompile(`^\s*\n`)
)

func skontoValid(terms string) bool {
	found := false
	for l := range strings.Lines(terms) {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "#") {
			if !skontoLine.MatchString(l) {
				return false
			}
			found = true
		}
	}
	if !found {
		return true
	}
	parts := hashes.Split(terms, -1)
	return lineBreak.MatchString(parts[len(parts)-1])
}

func compactIBAN(s string) string { return strings.Join(strings.Fields(s), "") }

var ibanForm = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Za-z0-9]{1,30}$`)

// ibanValid checks the form and the check digits (ISO 13616, mod 97).
func ibanValid(iban string) bool {
	if !ibanForm.MatchString(iban) {
		return false
	}
	rem := 0
	for _, c := range strings.ToUpper(iban[4:] + iban[:4]) {
		if c >= 'A' {
			rem = (rem*100 + int(c-'A') + 10) % 97
		} else {
			rem = (rem*10 + int(c-'0')) % 97
		}
	}
	return rem == 1
}
