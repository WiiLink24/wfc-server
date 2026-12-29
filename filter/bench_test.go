package filter

import "testing"

const mkwBenchExpr = `dwc_mver = 90 and dwc_pid != 43 and maxplayers = 11 and numplayers < 11 and dwc_mtype = 0 and dwc_hoststate = 2 and dwc_suspend = 0 and (rk = 'vs' and ev >= 4250 and ev <= 5750 and p = 0)`

var mkwBenchCtx = map[string]string{
	"gamename": "mariokartwii",
	"dwc_mver": "90", "dwc_pid": "100", "maxplayers": "11", "numplayers": "5",
	"dwc_mtype": "0", "dwc_hoststate": "2", "dwc_suspend": "0", "rk": "vs_2", "ev": "1", "p": "0",
}

func BenchmarkParseFilter(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(mkwBenchExpr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvalFilter(b *testing.B) {
	tree, err := Parse(mkwBenchExpr)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Eval(tree, mkwBenchCtx, "mariokartwii"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvalLike(b *testing.B) {
	expr := `name LIKE 'mario%kart_wii'`
	tree, err := Parse(expr)
	if err != nil {
		b.Fatal(err)
	}
	ctx := map[string]string{
		"name": "mariosuperkart1wii",
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Eval(tree, ctx, "mariokartwii"); err != nil {
			b.Fatal(err)
		}
	}
}
