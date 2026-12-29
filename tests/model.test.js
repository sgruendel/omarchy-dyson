// Run with: node --test tests/*.test.js
const assert = require("node:assert/strict")
const fs = require("node:fs")
const path = require("node:path")
const test = require("node:test")

const root = path.join(__dirname, "..")
const source = fs.readFileSync(path.join(root, "Model.js"), "utf8").replace(/^\.pragma library$/m, "")
const names = [...source.matchAll(/^(?:function|var) (\w+)/gm)].map(match => match[1])
const Model = new Function(`${source}; return {${names.join(",")}}`)()

test("air levels follow the WHO guideline", () => {
  assert.deepEqual([0, 15, 16, 35, 36, null, undefined].map(Model.airLevel),
    ["good", "good", "elevated", "elevated", "high", "unknown", "unknown"])
})

test("the bar only alerts when there is something to do", () => {
  const ready = {status: "ready", on: true, pm25: 5, faults: []}
  assert.equal(Model.needsAttention(ready), false)
  assert.equal(Model.needsAttention({...ready, pm25: 40}), true)
  assert.equal(Model.needsAttention({...ready, faults: ["fltr"]}), true)
  assert.equal(Model.needsAttention({status: "unauthorized"}), true)
  assert.equal(Model.needsAttention({status: "offline"}), false)
  assert.equal(Model.needsAttention(null), false)
})

test("speeds stay within the purifier's range", () => {
  assert.deepEqual([-3, 0, 1, 4.6, 10, 99, NaN].map(Model.clampSpeed), [1, 1, 1, 5, 10, 10, 1])
})

test("the tooltip lists the particle readings that exist", () => {
  const lines = snapshot => Model.particleLines(snapshot, String)
  assert.deepEqual(lines({pm25: 0, pm10: 4}), ["PM2.5: 0 µg/m³", "PM10: 4 µg/m³"])
  assert.deepEqual(lines({pm25: 3, pm10: null}), ["PM2.5: 3 µg/m³"])
  assert.deepEqual(lines({}), [])
})

test("fault codes with markup or odd characters are dropped", () => {
  assert.equal(Model.faultList(["fltr", "<img src=x>", "amf5"]), "fltr, amf5")
  assert.equal(Model.faultList(undefined), "")
})

test("the login command survives awkward paths", () => {
  assert.equal(Model.shellQuote("/a b/it's/$(x)"), "'/a b/it'\\''s/$(x)'")
})

test("chart points are filtered, ordered and split at gaps", () => {
  const points = Model.chartPoints([{t: 90, v: 2}, {t: 50, v: 1}, {t: 1, v: 9}, {t: 200, v: 9}, {t: 60, v: "x"}, null, {t: 52, v: 3}], 100, 60)
  assert.deepEqual(points.map(p => p.t), [50, 52, 90])
  assert.deepEqual(Model.chartRuns(points, 10).map(run => run.length), [2, 1])
  assert.deepEqual(Model.chartRuns([], 10), [])
  assert.equal(Model.nearestPoint(points, 70).t, 52)
  assert.equal(Model.nearestPoint([], 70), null)
  assert.ok(Model.chartMaximum(points) > Model.pm25Guideline)
  assert.deepEqual(Model.chartPoints(null, 100, 60), [])
})

test("points without a usable PM10 reading are left out of its line", () => {
  const points = [{t: 1, v: 2}, {t: 2, v: 3, pm10: 5}, {t: 3, v: 3, pm10: -1}, {t: 4, v: 3, pm10: "x"}]
  assert.deepEqual(Model.chartSeries(points, "pm10"), [{t: 2, v: 5}])
  assert.equal(Model.chartSeries(points, "v").length, 4)
})

test("every language has every string, with the same placeholders", () => {
  const load = file => JSON.parse(fs.readFileSync(path.join(root, "i18n", file), "utf8"))
  const english = load("en.json")
  const placeholders = text => (text.match(/%\d/g) || []).sort().join()
  for (const file of fs.readdirSync(path.join(root, "i18n"))) {
    const strings = load(file)
    assert.deepEqual(Object.keys(strings).sort(), Object.keys(english).sort(), file)
    for (const key in english) assert.equal(placeholders(strings[key]), placeholders(english[key]), `${file}: ${key}`)
  }
})

test("every status and error the backend sends has a message", () => {
  const english = JSON.parse(fs.readFileSync(path.join(root, "i18n", "en.json"), "utf8"))
  const go = fs.readFileSync(path.join(root, "app.go"), "utf8") + fs.readFileSync(path.join(root, "commands.go"), "utf8")
  for (const [, status] of go.matchAll(/^\s+Status\w+\s+Status = "(\w+)"/gm))
    if (status !== "ready") assert.ok(english[Model.problemKey(status)], status)
  const codes = [...go.matchAll(/ErrorCode = "(\w+)"/g)]
  assert.equal(codes.length, 3)
  for (const [, code] of codes) assert.ok(english["error." + code], code)
})
