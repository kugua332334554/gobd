package layerx

// privScanFor returns wire slots for client-private constructors. Generated
// types come from privScanGen; the hand-written client-only types are listed
// here. Slot constants mirror scan.go:
// scPrim=0, scFlags=1, scObj=2, scVecPrim=3, scVecObj=4, scVecVecPrim=5,
// scVecVecObj=6 and prim pInt=1, pLong=2, pString=7.
func privScanFor(s Sym) ([]scanField, bool) {
	switch s {
	case SymPrivWebViewResult:
		return []scanField{{2, 0, -1, 0, 0}, {4, 0, -1, 0, 0}}, true
	case SymPrivGetStatsURL:
		return []scanField{{1, 0, -1, 0, 0}, {2, 0, -1, 0, 0}, {0, 7, -1, 0, 0}}, true
	case SymPrivGetAllChats:
		return []scanField{{3, 2, -1, 0, 0}}, true
	case SymPrivForwardMessage:
		return []scanField{{2, 0, -1, 0, 0}, {0, 1, -1, 0, 0}, {0, 2, -1, 0, 0}}, true
	case SymPrivReportReaction:
		return []scanField{{2, 0, -1, 0, 0}, {0, 1, -1, 0, 0}, {2, 0, -1, 0, 0}}, true
	case SymPrivGetWebViewResult:
		return []scanField{{2, 0, -1, 0, 0}, {2, 0, -1, 0, 0}, {0, 2, -1, 0, 0}}, true
	case SymPrivSetWebViewResult:
		return []scanField{{0, 2, -1, 0, 0}}, true
	case SymPrivSendWebViewResultMessage:
		return []scanField{{0, 2, -1, 0, 0}}, true
	case SymPrivRequestRecurringPayment:
		return []scanField{{2, 0, -1, 0, 0}, {0, 7, -1, 0, 0}, {2, 0, -1, 0, 0}}, true
	case SymPrivImportCard:
		return []scanField{{3, 1, -1, 0, 0}}, true
	case SymPrivDeleteFolder:
		return []scanField{{0, 1, -1, 0, 0}}, true
	}
	return privScanGen(s)
}
