# Comments are one line of at most 80 characters, as comment-conventions.md says.
function marker(file) {
  if (file ~ /\.go$/) return "//"
  if (file ~ /\.sql$/) return "--"
  return "#"
}

function kind(line, m,    text) {
  if (index(line, m) == 0) return ""
  text = line
  sub(/^[ \t]+/, "", text)
  if (substr(text, 1, length(m)) != m) return ""
  if (text ~ /^\/\/(go:|nolint|line )/ || text ~ /^#!/ || text ~ /^-- (name:|\+goose|squawk-)/) return ""
  if (text ~ /^# [A-Z][A-Z0-9_]*=/ || text ~ /^# yaml-language-server:/) return ""
  return text
}

FNR == 1 { previous = "" }

{
  text = kind($0, marker(FILENAME))
  if (text == "") { previous = ""; next }
  body = substr(text, length(marker(FILENAME)) + 1)
  sub(/^ /, "", body)
  if (length(body) > 80) { printf "%s:%d: comment longer than 80 characters\n", FILENAME, FNR; bad = 1 }
  if (previous != "") { printf "%s:%d: comment of more than one line\n", FILENAME, FNR; bad = 1 }
  previous = text
}

END { exit bad }
