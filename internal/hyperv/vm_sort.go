package hyperv

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// naturalCompare 按“人类习惯”比较名称：数字段按数值大小比较，
// 而不是按字符串逐位比较。这样虚拟机win10-2 会排在 win10-10 前面。
func naturalCompare(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ra, sizeA := utf8.DecodeRuneInString(a[ia:])
		rb, sizeB := utf8.DecodeRuneInString(b[ib:])
		if isASCIIDigit(ra) && isASCIIDigit(rb) {
			ja, jb := ia, ib
			for ja < len(a) && isASCIIDigit(rune(a[ja])) {
				ja++
			}
			for jb < len(b) && isASCIIDigit(rune(b[jb])) {
				jb++
			}
			na := strings.TrimLeft(a[ia:ja], "0")
			nb := strings.TrimLeft(b[ib:jb], "0")
			if na == "" {
				na = "0"
			}
			if nb == "" {
				nb = "0"
			}
			if len(na) != len(nb) {
				return len(na) - len(nb)
			}
			if diff := strings.Compare(na, nb); diff != 0 {
				return diff
			}
			ia, ib = ja, jb
			continue
		}
		lowerA := unicode.ToLower(ra)
		lowerB := unicode.ToLower(rb)
		if lowerA != lowerB {
			if lowerA < lowerB {
				return -1
			}
			return 1
		}
		ia += sizeA
		ib += sizeB
	}
	return (len(a) - ia) - (len(b) - ib)
}

func isASCIIDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

// sortVMsByName 对虚拟机列表做自然排序，供列表与下拉框统一使用。
func sortVMsByName(vms []VM) {
	sort.SliceStable(vms, func(i, j int) bool {
		return naturalCompare(vms[i].Name, vms[j].Name) < 0
	})
}
