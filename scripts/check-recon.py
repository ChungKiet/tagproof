#!/usr/bin/env python3
"""Works a reconciliation out a second time, in SQL, and compares it with what TagProof says.

It shares no code with TagProof: the two files are read with Python's csv module into SQLite, and every number comes from a
query below. If both agree, a mistake would have to be made twice, in two languages.

  python scripts/check-recon.py orders.csv ga4.csv recon-report/report.json   compare one result, order by order
  python scripts/check-recon.py orders.csv ga4.csv                            only show the numbers
  python scripts/check-recon.py --selftest dist/tagproof-recon                three made-up months, one after the other

The orders are a Shopify export, the purchases a GA4 report (transaction id, purchases, revenue) or a list with one line per
purchase. The rules are those of docs/reconciliation-data.md. Not worked out here: ids that differ only in leading zeros or in
upper and lower case, days without data that a file does not mention, and which amount a tool means. If a file has them, the
two results differ, and the script says where.
Needs nothing but Python 3.9. Prints the ends of ids only.
"""
import csv, io, json, os, random, sqlite3, subprocess, sys, tempfile
from datetime import datetime, timedelta, timezone

EXCLUDED = ("cancelled", "canceled", "voided", "refunded", "test")


def cents(text):
    text = (text or "").strip().replace(",", "")
    return round(float(text) * 100) if text else None


def when(text):
    text = (text or "").strip()
    for form in ("%Y-%m-%d %H:%M:%S %z", "%Y-%m-%dT%H:%M:%S%z", "%Y-%m-%d %H:%M:%S", "%Y-%m-%d", "%Y%m%d"):
        try:
            t = datetime.strptime(text.replace("Z", "+0000") if form.endswith("T%H:%M:%S%z") else text, form)
            return t if t.tzinfo else t.replace(tzinfo=timezone.utc)
        except ValueError:
            pass
    raise SystemExit(f"cannot read the time {text!r}")


def column(header, *names):
    low = [h.strip().lower().replace("_", " ") for h in header]
    return next((low.index(n) for n in names if n in low), None)


def load(db, orders, purchases):
    db.executescript("""
      CREATE TABLE lines(line INTEGER, name TEXT, id TEXT, day TEXT, utc REAL, status TEXT, cancelled INTEGER, gateway TEXT, source TEXT, currency TEXT, total INTEGER);
      CREATE TABLE hits(line INTEGER, id TEXT, day TEXT, n INTEGER, value INTEGER);
      CREATE TABLE covers(first TEXT, last TEXT, before REAL);""")
    with open(orders, newline="", encoding="utf-8-sig") as f:
        rows = csv.reader(f)
        h = next(rows)
        at = {k: column(h, *n) for k, n in {"name": ("name",), "id": ("id",), "created": ("created at",), "status": ("financial status",), "cancelled": ("cancelled at",),
              "gateway": ("payment method",), "source": ("source",), "currency": ("currency",), "total": ("total",)}.items()}
        before = rows.line_num
        for r in rows:
            line, before = before + 1, rows.line_num  # a quoted field can hold line breaks: the line it starts on counts
            if not any(r):
                continue
            get = lambda k: r[at[k]].strip() if at[k] is not None and at[k] < len(r) else ""
            t = when(get("created"))
            db.execute("INSERT INTO lines VALUES(?,?,?,?,?,?,?,?,?,?,?)", (line, get("name").lstrip("#").lower(), get("id").lower(), t.date().isoformat(), t.timestamp(),
                       get("status").lower(), bool(get("cancelled")), get("gateway").lower(), get("source").lower(), get("currency").upper(), cents(get("total"))))
    first = last = None
    with open(purchases, newline="", encoding="utf-8-sig") as f:
        text, skipped = f.read().splitlines(True), 0
    while text and (text[0].startswith("#") or not text[0].strip()):
        for mark in ("# Start date:", "# End date:", "# Ngày bắt đầu:", "# Ngày kết thúc:"):
            if text[0].startswith(mark):
                day = when(text[0][len(mark):]).date().isoformat()
                first, last = (day, last) if "Start" in mark or "bắt đầu" in mark else (first, day)
        text.pop(0)
        skipped += 1
    rows = csv.reader(io.StringIO("".join(text)))
    h = next(rows)
    i, n, v, d = column(h, "transaction id", "transactionid", "id giao dịch"), column(h, "ecommerce purchases", "purchases", "ecommercepurchases", "giao dịch mua hàng thương mại điện tử"), column(h, "purchase revenue", "value", "purchaserevenue", "doanh thu từ giao dịch mua hàng"), column(h, "timestamp", "date", "time")
    for r in rows:
        if any(r):
            db.execute("INSERT INTO hits VALUES(?,?,?,?,?)", (rows.line_num + skipped, r[i].strip().lstrip("#").lower(), when(r[d]).date().isoformat() if d is not None else None,
                       int(r[n]) if n is not None else 1, cents(r[v]) if v is not None else None))
    db.execute("INSERT INTO covers VALUES(?,?,?)", (first, last, os.path.getmtime(purchases) - 48 * 3600))


def answer(db):
    one = lambda q, *a: db.execute(q, a).fetchone()[0]
    # The tool got the ids of one column of the export: the one that finds more of them.
    key = max(("name", "id"), key=lambda c: one(f"SELECT count(DISTINCT h.id) FROM hits h JOIN lines l ON l.{c}=h.id WHERE h.id<>''"))
    marks = ",".join("?" * len(EXCLUDED))
    db.execute(f"""CREATE TEMP TABLE placed AS
      SELECT {key} AS id, min(line) AS line, min(day) AS day, min(utc) AS utc, max(currency) AS currency, max(total) AS total, max(status) AS status,
             max(cancelled) AS cancelled, max(gateway LIKE '%bogus%') AS test, max(source) AS source, 'compared' AS place
      FROM lines WHERE name<>'' GROUP BY name""")
    db.execute(f"UPDATE placed SET place='excluded' WHERE cancelled OR test OR status IN ({marks})", EXCLUDED)
    db.execute("UPDATE placed SET place='offsite' WHERE place='compared' AND source IN ('pos','point of sale','shopify_draft_order','draft_order','draft order','draft orders')")
    db.execute("UPDATE placed SET place='pending' WHERE place='compared' AND utc>(SELECT before FROM covers)")
    db.execute("""UPDATE placed SET place='period' WHERE place='compared' AND id NOT IN (SELECT id FROM hits)
                  AND (day<(SELECT first FROM covers) OR day>(SELECT last FROM covers))""")
    out = {"column": key, "orders in the file": one("SELECT count(*) FROM placed")}
    for name, place in (("cancelled, refunded or test", "excluded"), ("not placed on the website", "offsite"), ("too recent to judge", "pending"), ("on days the file does not cover", "period"), ("compared", "compared")):
        out[name] = one("SELECT count(*) FROM placed WHERE place=?", place)
    got = "SELECT id, sum(n) AS n FROM hits GROUP BY id"
    out["received"] = one(f"SELECT count(*) FROM placed p JOIN ({got}) h ON h.id=p.id WHERE place='compared'")
    out["without a purchase"] = one(f"SELECT count(*) FROM placed p WHERE place='compared' AND NOT EXISTS (SELECT 1 FROM hits h WHERE h.id=p.id)")
    out["received more than once"] = one(f"SELECT count(*) FROM placed p JOIN ({got}) h ON h.id=p.id WHERE place='compared' AND h.n>1")
    out["purchases beyond the first"] = one(f"SELECT coalesce(sum(h.n-1),0) FROM placed p JOIN ({got}) h ON h.id=p.id WHERE place='compared' AND h.n>1")
    out["purchases of orders left out"] = one("SELECT coalesce(sum(n),0) FROM hits h JOIN placed p ON p.id=h.id WHERE place IN ('excluded','offsite')")
    # A purchase from a day without orders says nothing about an id.
    out["purchases of no order"] = one("""SELECT coalesce(sum(n),0) FROM hits h WHERE id<>'' AND NOT EXISTS (SELECT 1 FROM placed p WHERE p.id=h.id)
                                         AND (h.day IS NULL OR h.day BETWEEN (SELECT min(day) FROM placed) AND (SELECT max(day) FROM placed))""")
    money = lambda where: {c or "": s / 100 for c, s in db.execute(f"SELECT currency, sum(total) FROM placed p WHERE {where} GROUP BY currency HAVING sum(total)<>0 ORDER BY currency")}
    out["value of all that count"] = money("place NOT IN ('excluded','offsite')")
    out["value without a purchase"] = money("place='compared' AND NOT EXISTS (SELECT 1 FROM hits h WHERE h.id=p.id)")
    out["lines without a purchase"] = [r[0] for r in db.execute("SELECT line FROM placed p WHERE place='compared' AND NOT EXISTS (SELECT 1 FROM hits h WHERE h.id=p.id) ORDER BY line")]
    out["lines received more than once"] = [r[0] for r in db.execute(f"SELECT line FROM placed p JOIN ({got}) h ON h.id=p.id WHERE place='compared' AND h.n>1 ORDER BY line")]
    return out


def said(report, tool):
    r = json.load(open(report, encoding="utf-8"))["reconciliation"]
    d = next((x for x in r["destinations"] if x["name"] == tool), r["destinations"][0])
    if d.get("locked"):
        raise SystemExit("TagProof did not compare these orders one by one: " + d["locked"])
    steps = {s["text"]: abs(s["n"]) for s in d["steps"]}
    money = lambda s: {x["currency"]: x["value"] for x in s} if isinstance(s, list) else dict(s or {})
    group = lambda key: next((g for g in d["groups"] if g["key"] == key), {"items": [], "count": 0})
    lines = lambda key: sorted(i.get("line", 0) for i in group(key)["items"])
    out = {"column": d["id_column"].lower()}
    for k in ("orders in the file", "cancelled, refunded or test", "not placed on the website", "too recent to judge", "on days the file does not cover", "compared"):
        out[k] = steps.get(k, 0)
    out.update({"received": d["matched"], "without a purchase": d["missing"], "received more than once": d["duplicated"], "purchases beyond the first": d["extra_hits"],
                "purchases of no order": d["orphans"], "purchases of orders left out": d["excluded_hits"], "value of all that count": money(r["order_value"]), "value without a purchase": money(d["missing_value"]),
                "lines without a purchase": lines("missing"), "lines received more than once": lines("repeat")})
    for key, name in (("missing", "lines without a purchase"), ("repeat", "lines received more than once")):
        if group(key)["count"] > len(out[name]):  # the report lists the first ones only
            out[name] = None
    return out


def same(a, b):
    if isinstance(a, dict) and isinstance(b, dict):
        return a.keys() == b.keys() and all(abs(a[k] - b[k]) < 0.005 for k in a)
    return a == b


def compare(orders, purchases, report=None, tool="ga4", quiet=False):
    db = sqlite3.connect(":memory:")
    load(db, orders, purchases)
    mine, theirs, bad = answer(db), said(report, tool) if report else None, 0
    for k, v in mine.items():
        show = lambda x: "not listed in full" if x is None else f"{len(x)} lines" if isinstance(x, list) else ", ".join(f"{n:,.2f} {c}".strip() for c, n in x.items()) or "0" if isinstance(x, dict) else str(x)
        if quiet:
            bad += not (theirs[k] is None or same(v, theirs[k]))
            continue
        if theirs is None:
            print(f"  {k:34} {show(v)}")
            continue
        ok = theirs[k] is None or same(v, theirs[k])
        bad += not ok
        print(f"  {'=' if ok else '✗'} {k:34} SQL {show(v):28} TagProof {show(theirs[k])}")
        if not ok and isinstance(v, list):
            print(f"      only in SQL: lines {sorted(set(v) - set(theirs[k]))[:10]}, only in TagProof: lines {sorted(set(theirs[k]) - set(v))[:10]}")
    return bad, mine


def month(folder, year, number, seed, by_name, currencies, header):
    """Makes up one month and says what is true about it."""
    rnd, zone = random.Random(seed), timezone(timedelta(hours=7))
    start = datetime(year, number, 1, tzinfo=zone)
    days = (datetime(year + number // 12, number % 12 + 1, 1, tzinfo=zone) - start).days
    truth = {"without a purchase": 0, "received more than once": 0, "compared": 0, "value without a purchase": {}}
    lines, hits, n = [], [], seed * 1000
    first_day = 4 if header == "short" else 1
    for day in range(1, days + 1):
        for _ in range(rnd.randint(8, 25)):
            n += 1
            at = start + timedelta(days=day - 1, seconds=rnd.randrange(86400))
            goods, currency = rnd.randint(500, 30000), rnd.choice(currencies)
            total, kind = goods + 495 + goods // 10, rnd.random()
            status, cancelled, source, gateway = "paid", "", "web", "Shopify Payments"
            if kind < .03: cancelled = (at + timedelta(hours=5)).strftime("%Y-%m-%d %H:%M:%S %z")
            elif kind < .05: status = "refunded"
            elif kind < .08: source = "pos"
            elif kind < .09: gateway = "Bogus Gateway"
            counts = kind >= .09
            name, ident, stamp, money = f"#{n}", str(6_000_000_000_000 + n * 7919), at.strftime("%Y-%m-%d %H:%M:%S %z"), lambda c: f"{c / 100:.2f}"
            lines.append([name, status, currency, money(goods), "4.95", money(goods // 10), money(total), stamp, "Cup, blue\nlarge" if rnd.random() < .1 else "Cup", cancelled, gateway, ident, source])
            for _ in range(rnd.choice([0, 0, 0, 1, 2])):
                lines.append([name, "", "", "", "", "", "", stamp, "Mug", "", "", "", ""])
            times = 0 if source == "pos" else 0 if rnd.random() < .08 else 2 if rnd.random() < .03 else 1
            if day < first_day:
                times = 0
            elif counts:
                truth["compared"] += 1
                truth["received more than once"] += times > 1
                if not times:
                    truth["without a purchase"] += 1
                    truth["value without a purchase"][currency] = truth["value without a purchase"].get(currency, 0) + total / 100
            if times:
                hits.append((name if by_name else ident, at, times, goods, currency))
    hits += [(f"T-{seed}-{k}", start + timedelta(days=10, hours=k), 1, 100, currencies[0]) for k in range(3)]  # of no order
    rnd.shuffle(hits)
    orders, ga4 = os.path.join(folder, "orders.csv"), os.path.join(folder, "ga4.csv")
    with open(orders, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow("Name,Financial Status,Currency,Subtotal,Shipping,Taxes,Total,Created at,Lineitem name,Cancelled at,Payment Method,Id,Source".split(","))
        w.writerows(lines)
    with open(ga4, "w", newline="", encoding="utf-8") as f:
        if header != "events":
            f.write(f"# Transactions\n# Start date: {year}{number:02}{first_day:02}\n# End date: {year}{number:02}{days:02}\n")
        w = csv.writer(f)
        if header == "events":  # one line per purchase, with its time
            w.writerow(["transaction_id", "value", "currency", "timestamp"])
            w.writerows([i, f"{v / 100:.2f}", c, at.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")] for i, at, times, v, c in hits for _ in range(times))
        else:
            w.writerow(["Transaction ID", "Ecommerce purchases", "Purchase revenue"])
            w.writerows([i, times, f"{v * times / 100:.2f}"] for i, _, times, v, _ in hits)
    return orders, ga4, truth


def selftest(program):
    bad = 0
    for number, seed, by_name, currencies, header, about in ((9, 11, False, ["USD"], "whole", "September: a GA4 report, the long id"), (10, 23, False, ["USD", "EUR"], "events", "October: one line per purchase, two currencies"),
                                                             (11, 37, True, ["VND"], "short", "November: the report begins on the 4th, the order number is sent")):
        with tempfile.TemporaryDirectory() as folder:
            orders, ga4, truth = month(folder, 2026, number, seed, by_name, currencies, header)
            old = datetime(2026, 12, 20, tzinfo=timezone.utc).timestamp()
            os.utime(ga4, (old, old))
            out = os.path.join(folder, "out")
            subprocess.run([os.path.abspath(program), "report", "--orders", orders, "--tracked", f"ga4={ga4}", "--out", out], check=True, stdout=subprocess.DEVNULL)
            print(about)
            wrong, mine = compare(orders, ga4, os.path.join(out, "report.json"))
            for k, v in truth.items():
                if not same(v, mine[k]):
                    wrong += 1
                    print(f"  ✗ {k}: SQL {mine[k]}, but made up were {v}")
            # A check that never fails proves nothing: one purchase less must show.
            with open(ga4, encoding="utf-8") as f:
                text = f.readlines()
            with open(ga4, "w", encoding="utf-8") as f:
                f.writelines(text[:-1])
            os.utime(ga4, (old, old))
            if not compare(orders, ga4, os.path.join(out, "report.json"), quiet=True)[0]:
                wrong += 1
                print("  ✗ a purchase was taken away and nothing was noticed")
            bad += wrong
    print("✗ they differ" if bad else "✓ three periods: SQL, TagProof and what was made up agree on every number")
    return bad


if __name__ == "__main__":
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    args = sys.argv[1:]
    if len(args) == 2 and args[0] == "--selftest":
        sys.exit(1 if selftest(args[1]) else 0)
    if len(args) not in (2, 3):
        sys.exit(__doc__)
    sys.exit(1 if compare(*args)[0] else 0)
