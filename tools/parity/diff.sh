# The shell parity harnesses' one diff helper, sourced (`. "$here/diff.sh"`)
# by machine.sh and real.sh.
#
# parity_diff <label> <ruby dir> <go dir> <file>...
#   Compares each named file of the Ruby side's directory with the Go side's.
#   For each that differs it prints `DIFF <label> (<file>):` (the word is
#   $parity_word when set) and the unified diff under it, indented. Sets
#   parity_differing to how many differ and returns 1 when any does.

parity_diff() {
  parity_label=$1
  parity_ruby=$2
  parity_go=$3
  shift 3
  parity_differing=0
  for parity_file in "$@"; do
    if ! cmp -s "$parity_ruby/$parity_file" "$parity_go/$parity_file"; then
      parity_differing=$((parity_differing + 1))
      echo "${parity_word:-DIFF} $parity_label ($parity_file):"
      diff -u -L "ruby $parity_file" -L "go $parity_file" "$parity_ruby/$parity_file" "$parity_go/$parity_file" |
        sed 's/^/  /'
    fi
  done
  [ "$parity_differing" -eq 0 ]
}
