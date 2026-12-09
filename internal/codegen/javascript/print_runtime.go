package javascript

const sovaPrintRuntime = `let __sovaPrintBuffer = "";
const __sovaHasStdout = typeof process !== "undefined" && process.stdout != null && typeof process.stdout.write === "function";
function __sovaIsOpaque(v) {
  if (v === null || typeof v !== "object" || Array.isArray(v) || v instanceof Error) return false;
  const proto = Object.getPrototypeOf(v);
  if (proto === Object.prototype || proto === null) return false;
  return typeof v.toString !== "function" || v.toString === Object.prototype.toString;
}
function __sovaFormat(v) {
  if (v === null || v === undefined) return "<nil>";
  if (typeof v === "string") return v;
  if (Array.isArray(v)) return "[" + v.map(__sovaFormat).join(" ") + "]";
  if (v instanceof Error) return v.message;
  if (typeof v === "object") {
    const proto = Object.getPrototypeOf(v);
    if (proto === Object.prototype || proto === null) {
      return "map[" + Object.keys(v).sort().map((k) => k + ":" + __sovaFormat(v[k])).join(" ") + "]";
    }
  }
  return String(v);
}
function __sovaPrint(v) {
  const text = __sovaFormat(v);
  if (__sovaHasStdout) { process.stdout.write(text); } else { __sovaPrintBuffer += text; }
}
function __sovaPrintln(v) {
  if (__sovaIsOpaque(v)) {
    if (__sovaPrintBuffer !== "") { console.log(__sovaPrintBuffer, v); __sovaPrintBuffer = ""; } else { console.log(v); }
    return;
  }
  const text = __sovaFormat(v);
  if (__sovaPrintBuffer !== "") { console.log(__sovaPrintBuffer + text); __sovaPrintBuffer = ""; } else { console.log(text); }
}`
