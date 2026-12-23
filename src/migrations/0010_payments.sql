-- Phase 5 placeholder payments: plans/passes, coin packs, orders and receipts.
-- Additive only. No card data, no provider secrets: the placeholder provider has
-- neither. Amounts are integer minor units (cents) and are always copied from the
-- plan by the server, never from a request.

CREATE TABLE IF NOT EXISTS plans (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE CHECK (length(slug) BETWEEN 1 AND 64),
  name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  kind TEXT NOT NULL DEFAULT 'subscription' CHECK (kind IN ('subscription','pass')),
  price_minor INTEGER NOT NULL CHECK (price_minor BETWEEN 0 AND 100000000),
  currency TEXT NOT NULL DEFAULT 'ZAR' CHECK (currency GLOB '[A-Z][A-Z][A-Z]'),
  billing_period TEXT NOT NULL CHECK (billing_period IN ('day','week','month','year','once')),
  period_days INTEGER NOT NULL DEFAULT 30 CHECK (period_days BETWEEN 0 AND 3660),
  benefits TEXT NOT NULL DEFAULT '',
  active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
  best_value INTEGER NOT NULL DEFAULT 0 CHECK (best_value IN (0,1)),
  sort INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS coin_packs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE CHECK (length(slug) BETWEEN 1 AND 64),
  name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  coins INTEGER NOT NULL CHECK (coins BETWEEN 0 AND 1000000),
  price_minor INTEGER NOT NULL CHECK (price_minor BETWEEN 0 AND 100000000),
  currency TEXT NOT NULL DEFAULT 'ZAR' CHECK (currency GLOB '[A-Z][A-Z][A-Z]'),
  active INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0,1)),
  sort INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS orders (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL,
  profile_id INTEGER NOT NULL DEFAULT 0,
  kind TEXT NOT NULL CHECK (kind IN ('plan','coin_pack')),
  plan_id INTEGER NOT NULL DEFAULT 0,
  coin_pack_id INTEGER NOT NULL DEFAULT 0,
  amount_minor INTEGER NOT NULL CHECK (amount_minor >= 0),
  currency TEXT NOT NULL DEFAULT 'ZAR',
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','paid','failed','cancelled','refunded')),
  provider TEXT NOT NULL DEFAULT 'placeholder' CHECK (length(provider) BETWEEN 1 AND 40),
  provider_ref TEXT NOT NULL DEFAULT '',
  failure_reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  paid_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_orders_user ON orders(user_id, created_at);
CREATE INDEX IF NOT EXISTS idx_orders_status ON orders(status, created_at);

CREATE TABLE IF NOT EXISTS receipts (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  order_id INTEGER NOT NULL UNIQUE REFERENCES orders(id),
  user_id INTEGER NOT NULL,
  profile_id INTEGER NOT NULL DEFAULT 0,
  description TEXT NOT NULL DEFAULT '',
  amount_minor INTEGER NOT NULL CHECK (amount_minor >= 0),
  currency TEXT NOT NULL DEFAULT 'ZAR',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_receipts_user ON receipts(user_id, created_at);

-- Starting storefront from the design. Admin can edit or delete every row; the
-- INSERT ... WHERE NOT EXISTS keeps this one-time (a migration runs once, and the
-- guard also makes a rerun harmless).
INSERT INTO plans(slug,name,kind,price_minor,currency,billing_period,period_days,benefits,active,best_value,sort,created_at,updated_at)
SELECT 'monthly','Monthly membership','subscription',7900,'ZAR','month',30,
  'Unlimited access to all dramas
New episodes every week
Ad-free HD streaming',1,0,10,strftime('%s','now'),strftime('%s','now')
WHERE NOT EXISTS (SELECT 1 FROM plans);

INSERT INTO plans(slug,name,kind,price_minor,currency,billing_period,period_days,benefits,active,best_value,sort,created_at,updated_at)
SELECT 'yearly','Yearly membership','subscription',69900,'ZAR','year',365,
  'Unlimited access to all dramas
New episodes every week
Ad-free HD streaming
Best value: save 26%',1,1,20,strftime('%s','now'),strftime('%s','now')
WHERE (SELECT COUNT(*) FROM plans)=1;

INSERT INTO plans(slug,name,kind,price_minor,currency,billing_period,period_days,benefits,active,best_value,sort,created_at,updated_at)
SELECT '30-day-pass','30-day pass','pass',8900,'ZAR','once',30,
  '30 days of unlimited access
Does not renew
Cancel any time',1,0,30,strftime('%s','now'),strftime('%s','now')
WHERE (SELECT COUNT(*) FROM plans)=2;

-- Coins stay off in this phase: the packs exist for the admin editor but checkout
-- refuses them, so they are seeded inactive.
INSERT INTO coin_packs(slug,name,coins,price_minor,currency,active,sort,created_at,updated_at)
SELECT 'starter','Starter Pack',100,1900,'ZAR',0,10,strftime('%s','now'),strftime('%s','now')
WHERE NOT EXISTS (SELECT 1 FROM coin_packs);
INSERT INTO coin_packs(slug,name,coins,price_minor,currency,active,sort,created_at,updated_at)
SELECT 'value','Value Pack',500,8900,'ZAR',0,20,strftime('%s','now'),strftime('%s','now')
WHERE (SELECT COUNT(*) FROM coin_packs)=1;
INSERT INTO coin_packs(slug,name,coins,price_minor,currency,active,sort,created_at,updated_at)
SELECT 'mega','Mega Pack',1000,16900,'ZAR',0,30,strftime('%s','now'),strftime('%s','now')
WHERE (SELECT COUNT(*) FROM coin_packs)=2;
