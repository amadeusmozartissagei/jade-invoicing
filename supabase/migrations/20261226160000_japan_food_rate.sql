-- Food in Japan is taxed at 1% from 1 April 2027 to 31 March 2029 (ADR 0024).
--
-- 8% stays open-ended next to it: newspapers keep it, the transitional cases
-- keep it, and food returns to it on 1 April 2029
-- (docs/domain/japan-qualified-invoice.md, "Tax rates").
--
-- Additive: the version of the API that runs when this is pushed accepts the
-- rate, and prints it without the reduced-rate mark (※). No supply date can
-- need it before April 2027.
insert into app.tax_rates (jurisdiction, tax_category, rate, valid_from, valid_to) values
  ('JP', 'S', 1.00, '2027-04-01', '2029-03-31'); -- [NTA-FOOD-QA]
