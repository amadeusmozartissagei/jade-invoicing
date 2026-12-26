package cii

import "encoding/xml"

// The elements of a CII file, in the order its schema (D16B) requires. The
// prefixes are written out in the tags, because encoding/xml would otherwise
// repeat the namespace on every element.

type invoiceXML struct {
	XMLName   xml.Name `xml:"rsm:CrossIndustryInvoice"`
	RSM       string   `xml:"xmlns:rsm,attr"`
	RAM       string   `xml:"xmlns:ram,attr"`
	UDT       string   `xml:"xmlns:udt,attr"`
	QDT       string   `xml:"xmlns:qdt,attr"`
	Process   string   `xml:"rsm:ExchangedDocumentContext>ram:BusinessProcessSpecifiedDocumentContextParameter>ram:ID"` // BT-23
	Guideline string   `xml:"rsm:ExchangedDocumentContext>ram:GuidelineSpecifiedDocumentContextParameter>ram:ID"`       // BT-24
	ID        string   `xml:"rsm:ExchangedDocument>ram:ID"`                                                             // BT-1
	TypeCode  string   `xml:"rsm:ExchangedDocument>ram:TypeCode"`                                                       // BT-3
	IssueDate dateXML  `xml:"rsm:ExchangedDocument>ram:IssueDateTime"`                                                  // BT-2
	Note      *string  `xml:"rsm:ExchangedDocument>ram:IncludedNote>ram:Content"`                                       // BT-22
	Trade     tradeXML `xml:"rsm:SupplyChainTradeTransaction"`
}

type tradeXML struct {
	Lines          []lineXML     `xml:"ram:IncludedSupplyChainTradeLineItem"`
	BuyerReference *string       `xml:"ram:ApplicableHeaderTradeAgreement>ram:BuyerReference"` // BT-10
	Seller         partyXML      `xml:"ram:ApplicableHeaderTradeAgreement>ram:SellerTradeParty"`
	Buyer          partyXML      `xml:"ram:ApplicableHeaderTradeAgreement>ram:BuyerTradeParty"`
	OrderReference *string       `xml:"ram:ApplicableHeaderTradeAgreement>ram:BuyerOrderReferencedDocument>ram:IssuerAssignedID"` // BT-13
	Delivery       deliveryXML   `xml:"ram:ApplicableHeaderTradeDelivery"`
	Settlement     settlementXML `xml:"ram:ApplicableHeaderTradeSettlement"`
}

// deliveryXML is required by the schema even when it is empty.
type deliveryXML struct {
	Date *dateXML `xml:"ram:ActualDeliverySupplyChainEvent>ram:OccurrenceDateTime"` // BT-72
}

type lineXML struct {
	ID          string     `xml:"ram:AssociatedDocumentLineDocument>ram:LineID"`                                                          // BT-126
	Name        string     `xml:"ram:SpecifiedTradeProduct>ram:Name"`                                                                     // BT-153
	Description *string    `xml:"ram:SpecifiedTradeProduct>ram:Description"`                                                              // BT-154
	Price       string     `xml:"ram:SpecifiedLineTradeAgreement>ram:NetPriceProductTradePrice>ram:ChargeAmount"`                         // BT-146
	PriceBase   *quantity  `xml:"ram:SpecifiedLineTradeAgreement>ram:NetPriceProductTradePrice>ram:BasisQuantity"`                        // BT-149, BT-150
	Quantity    quantity   `xml:"ram:SpecifiedLineTradeDelivery>ram:BilledQuantity"`                                                      // BT-129, BT-130
	TaxType     string     `xml:"ram:SpecifiedLineTradeSettlement>ram:ApplicableTradeTax>ram:TypeCode"`                                   // always VAT
	Category    string     `xml:"ram:SpecifiedLineTradeSettlement>ram:ApplicableTradeTax>ram:CategoryCode"`                               // BT-151
	Rate        string     `xml:"ram:SpecifiedLineTradeSettlement>ram:ApplicableTradeTax>ram:RateApplicablePercent"`                      // BT-152
	Period      *periodXML `xml:"ram:SpecifiedLineTradeSettlement>ram:BillingSpecifiedPeriod"`                                            // BG-26
	Net         string     `xml:"ram:SpecifiedLineTradeSettlement>ram:SpecifiedTradeSettlementLineMonetarySummation>ram:LineTotalAmount"` // BT-131
}

type partyXML struct {
	ID           *string          `xml:"ram:ID"`   // BT-29
	Name         string           `xml:"ram:Name"` // BT-27, BT-44
	Organization *organizationXML `xml:"ram:SpecifiedLegalOrganization"`
	Contact      *contactXML      `xml:"ram:DefinedTradeContact"`                 // BG-6, BG-9
	Address      addressXML       `xml:"ram:PostalTradeAddress"`                  // BG-5, BG-8
	URI          *schemeID        `xml:"ram:URIUniversalCommunication>ram:URIID"` // BT-34, BT-49
	TaxIDs       []taxID          `xml:"ram:SpecifiedTaxRegistration"`
}

type organizationXML struct {
	ID          *string `xml:"ram:ID"`                  // BT-47
	TradingName *string `xml:"ram:TradingBusinessName"` // BT-28, BT-45
}

type contactXML struct {
	Name  *string `xml:"ram:PersonName"`                                         // BT-41, BT-56
	Phone *string `xml:"ram:TelephoneUniversalCommunication>ram:CompleteNumber"` // BT-42, BT-57
	Email *string `xml:"ram:EmailURIUniversalCommunication>ram:URIID"`           // BT-43, BT-58
}

type addressXML struct {
	PostCode    *string `xml:"ram:PostcodeCode"`           // BT-38, BT-53
	Line1       *string `xml:"ram:LineOne"`                // BT-35, BT-50
	Line2       *string `xml:"ram:LineTwo"`                // BT-36, BT-51
	Line3       *string `xml:"ram:LineThree"`              // BT-162, BT-163
	City        *string `xml:"ram:CityName"`               // BT-37, BT-52
	Country     *string `xml:"ram:CountryID"`              // BT-40, BT-55
	Subdivision *string `xml:"ram:CountrySubDivisionName"` // BT-39, BT-54
}

type schemeID struct {
	Scheme string `xml:"schemeID,attr"`
	Value  string `xml:",chardata"`
}

// taxID is BT-31 or BT-48 (scheme VA), or BT-32 (scheme FC).
type taxID struct {
	ID schemeID `xml:"ram:ID"`
}

type settlementXML struct {
	Currency     string        `xml:"ram:InvoiceCurrencyCode"`                  // BT-5
	PaymentMeans *meansXML     `xml:"ram:SpecifiedTradeSettlementPaymentMeans"` // BG-16
	Taxes        []headerTax   `xml:"ram:ApplicableTradeTax"`                   // BG-23
	Period       *periodXML    `xml:"ram:BillingSpecifiedPeriod"`               // BG-14
	Terms        *termsXML     `xml:"ram:SpecifiedTradePaymentTerms"`
	Totals       totalsXML     `xml:"ram:SpecifiedTradeSettlementHeaderMonetarySummation"` // BG-22
	Preceding    *precedingXML `xml:"ram:InvoiceReferencedDocument"`                       // BG-3
}

type meansXML struct {
	Code    string      `xml:"ram:TypeCode"`                                             // BT-81
	Account *accountXML `xml:"ram:PayeePartyCreditorFinancialAccount"`                   // BG-17
	BIC     *string     `xml:"ram:PayeeSpecifiedCreditorFinancialInstitution>ram:BICID"` // BT-86
}

type accountXML struct {
	IBAN string  `xml:"ram:IBANID"`      // BT-84
	Name *string `xml:"ram:AccountName"` // BT-85
}

type headerTax struct {
	Amount     string  `xml:"ram:CalculatedAmount"`      // BT-117
	Type       string  `xml:"ram:TypeCode"`              // always VAT
	Reason     *string `xml:"ram:ExemptionReason"`       // BT-120
	Basis      string  `xml:"ram:BasisAmount"`           // BT-116
	Category   string  `xml:"ram:CategoryCode"`          // BT-118
	ReasonCode *string `xml:"ram:ExemptionReasonCode"`   // BT-121
	Rate       string  `xml:"ram:RateApplicablePercent"` // BT-119
}

type termsXML struct {
	Description *string  `xml:"ram:Description"`     // BT-20
	Due         *dateXML `xml:"ram:DueDateDateTime"` // BT-9
}

type totalsXML struct {
	Lines    string         `xml:"ram:LineTotalAmount"`     // BT-106
	TaxBasis string         `xml:"ram:TaxBasisTotalAmount"` // BT-109
	Tax      currencyAmount `xml:"ram:TaxTotalAmount"`      // BT-110
	Grand    string         `xml:"ram:GrandTotalAmount"`    // BT-112
	Prepaid  *string        `xml:"ram:TotalPrepaidAmount"`  // BT-113
	Due      string         `xml:"ram:DuePayableAmount"`    // BT-115
}

type precedingXML struct {
	Number    string     `xml:"ram:IssuerAssignedID"`                          // BT-25
	IssueDate dateString `xml:"ram:FormattedIssueDateTime>qdt:DateTimeString"` // BT-26
}

type currencyAmount struct {
	Currency string `xml:"currencyID,attr"`
	Value    string `xml:",chardata"`
}

type quantity struct {
	Unit  string `xml:"unitCode,attr"`
	Value string `xml:",chardata"`
}

type periodXML struct {
	Start *dateXML `xml:"ram:StartDateTime"`
	End   *dateXML `xml:"ram:EndDateTime"`
}

type dateXML struct {
	Date dateString `xml:"udt:DateTimeString"`
}

// dateString is a date in format 102, YYYYMMDD.
type dateString struct {
	Format string `xml:"format,attr"`
	Value  string `xml:",chardata"`
}
