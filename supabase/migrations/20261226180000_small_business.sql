-- German small businesses (Kleinunternehmer, § 19 UStG): their supplies are
-- exempt, so their invoices show no VAT (ADR 0024).
--
-- Additive: two nullable columns that the version of the API which runs when
-- this is pushed neither reads nor writes.

-- The first and the last day on which the seller is a small business. Both
-- stay after the status has ended, because a supply keeps the rules of its own
-- day [BMF-KU, UStAE 19.7].
alter table app.seller_profiles
  add column small_business_from  date,
  add column small_business_until date,
  add constraint seller_profiles_small_business check (
    small_business_until is null
    or (small_business_from is not null and small_business_until >= small_business_from)
  );

-- Exempt since 2025; before, the tax was not charged (§ 19 Abs. 1 UStG).
insert into app.tax_rates (jurisdiction, tax_category, rate, valid_from) values
  ('DE', 'E', 0, '2025-01-01'); -- [UStG-19]
