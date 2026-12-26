-- German invoices without VAT: reverse charge, and the shape for small
-- businesses, which the next migration completes (ADR 0024).
--
-- Additive: every row that exists has category S and a rate above 0, and the
-- version of the API that runs when this is pushed writes no other.

-- ---------- 1. categories ----------

-- S standard and reduced rates, AE reverse charge (§ 13b UStG), E exempt,
-- which the platform uses for small businesses (§ 19 UStG) only.
alter table app.tax_rates
  drop constraint tax_rates_tax_category_check,
  add constraint tax_rates_tax_category_check check (tax_category in ('S', 'AE', 'E'));
alter table app.invoice_lines
  drop constraint invoice_lines_tax_category_check,
  add constraint invoice_lines_tax_category_check check (tax_category in ('S', 'AE', 'E'));
alter table app.invoice_tax_breakdowns
  drop constraint invoice_tax_breakdowns_tax_category_check,
  add constraint invoice_tax_breakdowns_tax_category_check check (tax_category in ('S', 'AE', 'E'));

-- ---------- 2. no VAT is a category, not a rate that somebody forgot ----------

-- S always has a rate, the others never do (EN 16931 BR-S-05, BR-AE-05,
-- BR-E-05), and a breakdown without a rate has no tax (BR-AE-09, BR-E-09).
alter table app.tax_rates
  add constraint tax_rates_category_has_rate check ((tax_category = 'S') = (rate > 0));
alter table app.invoice_lines
  add constraint invoice_lines_category_has_rate check ((tax_category = 'S') = (tax_rate > 0));
alter table app.invoice_tax_breakdowns
  add constraint invoice_tax_breakdowns_category_has_rate check ((tax_category = 'S') = (tax_rate > 0)),
  add constraint invoice_tax_breakdowns_untaxed check (tax_category = 'S' or tax_amount = 0);

-- ---------- 3. reverse charge ----------

-- Valid from the earliest supply date the platform accepts for Germany, like
-- the other German rows.
insert into app.tax_rates (jurisdiction, tax_category, rate, valid_from) values
  ('DE', 'AE', 0, '2025-01-01'); -- [UStG-13b], [UStG-14a]
