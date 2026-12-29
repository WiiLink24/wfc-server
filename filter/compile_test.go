package filter

import "testing"

func TestCompiledFilterEquivalence(t *testing.T) {
	cases := []struct {
		expr string
		game string
		ctx  map[string]string
		want bool
	}{
		{
			expr: mkwBenchExpr,
			game: "mariokartwii",
			ctx:  mkwBenchCtx,
			want: true, // MKWii ignores ev range and normalizes vs_2 -> vs
		},
		{
			expr: `dwc_mver = 90 and dwc_pid != 43 and rk = 'vs'`,
			game: "mariokartwii",
			ctx:  map[string]string{"dwc_mver": "90", "dwc_pid": "43", "rk": "vs_1"},
			want: false,
		},
		{
			expr: `dwc_mver = 90 and dwc_pid != 43 and rk = 'vs'`,
			game: "mariokartwii",
			ctx:  map[string]string{"dwc_mver": "90", "dwc_pid": "44", "rk": "bt_1"},
			want: false,
		},
		{
			expr: `dwc_mresv != dwc_pid and (name LIKE 'mario%kart_wii')`,
			game: "mariokartwii",
			ctx:  map[string]string{"dwc_mresv": "0", "dwc_pid": "10", "name": "mariosuperkart1wii"},
			want: true,
		},
		{
			// Falls back to EvalFast for OR/bitwise
			expr: `((20=auth)AND((1&mskdif)=mskdif))`,
			game: "fstarzerods",
			ctx:  map[string]string{"auth": "20", "mskdif": "1"},
			want: true,
		},
	}

	for _, tc := range cases {
		cf, err := ParseCachedCompiled(tc.expr, tc.game)
		if err != nil {
			t.Fatalf("ParseCachedCompiled(%q) err: %v", tc.expr, err)
		}
		got := cf.MatchHot(FillHotFields(tc.ctx))
		wantEval, err := Eval(cf.Tree, tc.ctx, tc.game)
		if err != nil {
			t.Fatalf("Eval(%q) err: %v", tc.expr, err)
		}
		if got != (wantEval != 0) || got != tc.want {
			t.Fatalf("expr %q: compiled=%v eval=%v want=%v (fast=%v)", tc.expr, got, wantEval != 0, tc.want, cf.fast)
		}
	}
	cf, _ := ParseCachedCompiled(`dwc_mver = 90 And (rk = 'vs' and p = 0)`, "mariokartwii")
	if got := cf.RKFilter(); got != "vs" {
		t.Fatalf("RKFilter() = %q, want %q", got, "vs")
	}
}

func BenchmarkCompiledMatch(b *testing.B) {
	cf, err := ParseCachedCompiled(mkwBenchExpr, "mariokartwii")
	if err != nil {
		b.Fatal(err)
	}
	hot := FillHotFields(mkwBenchCtx)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = cf.MatchHot(hot)
	}
}
