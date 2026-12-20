package rubyish

import "math"

// JSONFloat is how the json gem 3.3 writes a finite Float: fpconv_dtoa,
// its vendored Grisu2, which is not always the shortest representation,
// and its own notation thresholds ("1e+15", "0.00001", "100.0"). Ported
// from ext/json/ext/vendor/fpconv.c line for line.
func JSONFloat(d float64) string {
	var dest []byte
	neg := false
	if math.Signbit(d) {
		dest = append(dest, '-')
		neg = true
	}
	if d == 0 {
		return string(append(dest, "0.0"...))
	}
	var digits [18]byte
	k := 0
	n := grisu2(d, digits[:], &k)
	return string(append(dest, emitDigits(digits[:n], k, neg)...))
}

type fp struct {
	frac uint64
	exp  int
}

const (
	fpNpowers    = 87
	fpSteppowers = 8
	fpFirstpower = -348
	fpExpmax     = -32
	fpExpmin     = -60
	fpFracmask   = 0x000FFFFFFFFFFFFF
	fpExpmask    = 0x7FF0000000000000
	fpHiddenbit  = 0x0010000000000000
	fpExpbias    = 1023 + 52
)

var powersTen = [...]fp{
	{18054884314459144840, -1220}, {13451937075301367670, -1193},
	{10022474136428063862, -1166}, {14934650266808366570, -1140},
	{11127181549972568877, -1113}, {16580792590934885855, -1087},
	{12353653155963782858, -1060}, {18408377700990114895, -1034},
	{13715310171984221708, -1007}, {10218702384817765436, -980},
	{15227053142812498563, -954}, {11345038669416679861, -927},
	{16905424996341287883, -901}, {12595523146049147757, -874},
	{9384396036005875287, -847}, {13983839803942852151, -821},
	{10418772551374772303, -794}, {15525180923007089351, -768},
	{11567161174868858868, -741}, {17236413322193710309, -715},
	{12842128665889583758, -688}, {9568131466127621947, -661},
	{14257626930069360058, -635}, {10622759856335341974, -608},
	{15829145694278690180, -582}, {11793632577567316726, -555},
	{17573882009934360870, -529}, {13093562431584567480, -502},
	{9755464219737475723, -475}, {14536774485912137811, -449},
	{10830740992659433045, -422}, {16139061738043178685, -396},
	{12024538023802026127, -369}, {17917957937422433684, -343},
	{13349918974505688015, -316}, {9946464728195732843, -289},
	{14821387422376473014, -263}, {11042794154864902060, -236},
	{16455045573212060422, -210}, {12259964326927110867, -183},
	{18268770466636286478, -157}, {13611294676837538539, -130},
	{10141204801825835212, -103}, {15111572745182864684, -77},
	{11258999068426240000, -50}, {16777216000000000000, -24},
	{12500000000000000000, 3}, {9313225746154785156, 30},
	{13877787807814456755, 56}, {10339757656912845936, 83},
	{15407439555097886824, 109}, {11479437019748901445, 136},
	{17105694144590052135, 162}, {12744735289059618216, 189},
	{9495567745759798747, 216}, {14149498560666738074, 242},
	{10542197943230523224, 269}, {15709099088952724970, 295},
	{11704190886730495818, 322}, {17440603504673385349, 348},
	{12994262207056124023, 375}, {9681479787123295682, 402},
	{14426529090290212157, 428}, {10748601772107342003, 455},
	{16016664761464807395, 481}, {11933345169920330789, 508},
	{17782069995880619868, 534}, {13248674568444952270, 561},
	{9871031767461413346, 588}, {14708983551653345445, 614},
	{10959046745042015199, 641}, {16330252207878254650, 667},
	{12166986024289022870, 694}, {18130221999122236476, 720},
	{13508068024458167312, 747}, {10064294952495520794, 774},
	{14996968138956309548, 800}, {11173611982879273257, 827},
	{16649979327439178909, 853}, {12405201291620119593, 880},
	{9242595204427927429, 907}, {13772540099066387757, 933},
	{10261342003245940623, 960}, {15290591125556738113, 986},
	{11392378155556871081, 1013}, {16975966327722178521, 1039},
	{12648080533535911531, 1066},
}

var fpTens = [...]uint64{
	10000000000000000000, 1000000000000000000, 100000000000000000,
	10000000000000000, 1000000000000000, 100000000000000,
	10000000000000, 1000000000000, 100000000000,
	10000000000, 1000000000, 100000000,
	10000000, 1000000, 100000,
	10000, 1000, 100,
	10, 1,
}

func findCachedPow10(exp int, k *int) fp {
	const oneLogTen = 0.30102999566398114
	approx := int(-float64(exp+fpNpowers) * oneLogTen)
	idx := (approx - fpFirstpower) / fpSteppowers
	for {
		current := exp + powersTen[idx].exp + 64
		if current < fpExpmin {
			idx++
			continue
		}
		if current > fpExpmax {
			idx--
			continue
		}
		*k = fpFirstpower + idx*fpSteppowers
		return powersTen[idx]
	}
}

func buildFp(d float64) fp {
	bits := math.Float64bits(d)
	f := fp{frac: bits & fpFracmask, exp: int((bits & fpExpmask) >> 52)}
	if f.exp != 0 {
		f.frac += fpHiddenbit
		f.exp -= fpExpbias
	} else {
		f.exp = -fpExpbias + 1
	}
	return f
}

func normalize(f *fp) {
	for f.frac&fpHiddenbit == 0 {
		f.frac <<= 1
		f.exp--
	}
	const shift = 64 - 52 - 1
	f.frac <<= shift
	f.exp -= shift
}

func normalizedBoundaries(f fp) (lower, upper fp) {
	upper.frac = (f.frac << 1) + 1
	upper.exp = f.exp - 1
	for upper.frac&(fpHiddenbit<<1) == 0 {
		upper.frac <<= 1
		upper.exp--
	}
	const uShift = 64 - 52 - 2
	upper.frac <<= uShift
	upper.exp -= uShift
	lShift := 1
	if f.frac == fpHiddenbit {
		lShift = 2
	}
	lower.frac = (f.frac << lShift) - 1
	lower.exp = f.exp - lShift
	lower.frac <<= uint(lower.exp - upper.exp)
	lower.exp = upper.exp
	return
}

func multiply(a, b fp) fp {
	const lomask = 0x00000000FFFFFFFF
	ahBl := (a.frac >> 32) * (b.frac & lomask)
	alBh := (a.frac & lomask) * (b.frac >> 32)
	alBl := (a.frac & lomask) * (b.frac & lomask)
	ahBh := (a.frac >> 32) * (b.frac >> 32)
	tmp := (ahBl & lomask) + (alBh & lomask) + (alBl >> 32)
	tmp += 1 << 31
	return fp{ahBh + (ahBl >> 32) + (alBh >> 32) + (tmp >> 32), a.exp + b.exp + 64}
}

func roundDigit(digits []byte, ndigits int, delta, rem, kappa, frac uint64) {
	for rem < frac && delta-rem >= kappa && (rem+kappa < frac || frac-rem > rem+kappa-frac) {
		digits[ndigits-1]--
		rem += kappa
	}
}

func generateDigits(w, upper, lower fp, digits []byte, k *int) int {
	wfrac := upper.frac - w.frac
	delta := upper.frac - lower.frac
	oneExp := uint(-upper.exp)
	oneFrac := uint64(1) << oneExp
	part1 := upper.frac >> oneExp
	part2 := upper.frac & (oneFrac - 1)
	idx, kappa := 0, 10
	for i := 10; kappa > 0; i++ {
		div := fpTens[i]
		digit := part1 / div
		if digit != 0 || idx != 0 {
			digits[idx] = byte(digit) + '0'
			idx++
		}
		part1 -= digit * div
		kappa--
		tmp := (part1 << oneExp) + part2
		if tmp <= delta {
			*k += kappa
			roundDigit(digits, idx, delta, tmp, div<<oneExp, wfrac)
			return idx
		}
	}
	unit := 18
	for {
		part2 *= 10
		delta *= 10
		kappa--
		digit := part2 >> oneExp
		if digit != 0 || idx != 0 {
			digits[idx] = byte(digit) + '0'
			idx++
		}
		part2 &= oneFrac - 1
		if part2 < delta {
			*k += kappa
			roundDigit(digits, idx, delta, part2, oneFrac, wfrac*fpTens[unit])
			return idx
		}
		unit--
	}
}

func grisu2(d float64, digits []byte, k *int) int {
	w := buildFp(d)
	lower, upper := normalizedBoundaries(w)
	normalize(&w)
	var ck int
	cp := findCachedPow10(upper.exp, &ck)
	w = multiply(w, cp)
	upper = multiply(upper, cp)
	lower = multiply(lower, cp)
	lower.frac++
	upper.frac--
	*k = -ck
	return generateDigits(w, upper, lower, digits, k)
}

func emitDigits(digits []byte, k int, neg bool) []byte {
	ndigits := len(digits)
	exp := k + ndigits - 1
	if exp < 0 {
		exp = -exp
	}
	var dest []byte
	if k >= 0 && exp < 15 {
		dest = append(dest, digits...)
		for range k {
			dest = append(dest, '0')
		}
		return append(dest, '.', '0')
	}
	if k < 0 && (k > -7 || exp < 10) {
		offset := ndigits - absInt(k)
		if offset <= 0 {
			dest = append(dest, '0', '.')
			for range -offset {
				dest = append(dest, '0')
			}
			return append(dest, digits...)
		}
		dest = append(dest, digits[:offset]...)
		dest = append(dest, '.')
		return append(dest, digits[offset:]...)
	}
	maxDigits := 18
	if neg {
		maxDigits = 17
	}
	if ndigits > maxDigits {
		ndigits = maxDigits
	}
	dest = append(dest, digits[0])
	if ndigits > 1 {
		dest = append(dest, '.')
		dest = append(dest, digits[1:ndigits]...)
	}
	dest = append(dest, 'e')
	if k+ndigits-1 < 0 {
		dest = append(dest, '-')
	} else {
		dest = append(dest, '+')
	}
	cent := 0
	if exp > 99 {
		cent = exp / 100
		dest = append(dest, byte(cent)+'0')
		exp -= cent * 100
	}
	if exp > 9 {
		dec := exp / 10
		dest = append(dest, byte(dec)+'0')
		exp -= dec * 10
	} else if cent != 0 {
		dest = append(dest, '0')
	}
	return append(dest, byte(exp%10)+'0')
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
