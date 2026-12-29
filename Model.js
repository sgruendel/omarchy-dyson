.pragma library
// Display decisions without QML, tested in tests/model.test.js.

// WHO's 24-hour guideline for PM2.5, and its first interim target.
var pm25Guideline = 15
var pm25High = 35
var lowFilter = 10
var minSpeed = 1
var maxSpeed = 10

function isNumber(value) { return typeof value === "number" && isFinite(value) }

function airLevel(pm25) {
  if (!isNumber(pm25)) return "unknown"
  if (pm25 > pm25High) return "high"
  return pm25 > pm25Guideline ? "elevated" : "good"
}

function clampSpeed(speed) {
  return Math.max(minSpeed, Math.min(maxSpeed, Math.round(Number(speed) || minSpeed)))
}

// Problems that need the user's attention in the bar.
function needsAttention(snapshot) {
  if (!snapshot) return false
  if (["setup", "unauthorized", "keyring", "backend", "missing", "installFailed"].indexOf(snapshot.status) >= 0) return true
  return snapshot.status === "ready"
    && (airLevel(snapshot.pm25) === "high" || (snapshot.faults || []).length > 0)
}

// Which translated message explains why there are no readings; "" when fine.
function problemKey(status) {
  return status === "ready" ? "" : "status." + (status || "starting")
}

function needsInstall(status) { return status === "missing" || status === "installFailed" }
function needsLogin(status) { return status === "setup" || status === "unauthorized" }

function modeText(snapshot, speed, translate, format) {
  if (!snapshot.on) return translate("mode.off")
  if (snapshot.auto && !speed) return translate("mode.auto")
  return translate("mode.manual").arg(format(speed))
}

// One line per particle reading the purifier has sent.
function particleLines(snapshot, format) {
  return [["PM2.5", snapshot.pm25], ["PM10", snapshot.pm10]]
    .filter(function(reading) { return isNumber(reading[1]) })
    .map(function(reading) { return reading[0] + ": " + format(reading[1]) + " µg/m³" })
}

// Fault codes come from the network; anything unusual is left out.
function faultList(faults) {
  return (faults || []).filter(function(code) { return /^[a-z0-9]{1,8}$/i.test(String(code)) })
    .slice(0, 8).join(", ")
}

// Quotes one argument for bash.
function shellQuote(value) { return "'" + String(value).replace(/'/g, "'\\''") + "'" }

// Keeps finite, ordered points within the window.
function chartPoints(points, now, span) {
  return (Array.isArray(points) ? points : []).filter(function(p) {
    return p && isNumber(p.t) && isNumber(p.v) && p.v >= 0 && p.t >= now - span && p.t <= now
  }).sort(function(a, b) { return a.t - b.t })
}

// The particle size's readings as {t, v}. Older points have no PM10.
function chartSeries(points, key) {
  return points.filter(function(p) { return isNumber(p[key]) && p[key] >= 0 })
    .map(function(p) { return {t: p.t, v: p[key]} })
}

// Splits points where the purifier was unreachable, so no line bridges a gap.
function chartRuns(points, maxGap) {
  var runs = []
  for (var i = 0; i < points.length; ++i) {
    if (i === 0 || points[i].t - points[i - 1].t > maxGap) runs.push([])
    runs[runs.length - 1].push(points[i])
  }
  return runs
}

// The scale always includes the guideline, so clean air looks clean.
function chartMaximum(points) {
  return points.reduce(function(high, p) { return Math.max(high, p.v) }, pm25Guideline) * 1.15
}

function nearestPoint(points, time) {
  var best = null
  for (var i = 0; i < points.length; ++i)
    if (!best || Math.abs(points[i].t - time) < Math.abs(best.t - time)) best = points[i]
  return best
}
