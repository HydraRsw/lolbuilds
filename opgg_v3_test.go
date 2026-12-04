package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func v3Page(t *testing.T) []byte {
	tables := map[string]any{
		"champions": []any{
			map[string]any{"key": "DA_Vayne19", "name": "Vayne", "imageUrl": "https://c-tft-api.op.gg/v.jpg", "cost": 4, "ability": map[string]any{"name": "Ritmo", "description": "Pasiva"}, "traits": []any{map[string]any{"trait": 0}}},
			map[string]any{"key": "DA_Zac19", "name": "Zac", "imageUrl": "https://c-tft-api.op.gg/z.jpg", "cost": 2, "traits": []any{map[string]any{"trait": 1}}},
		},
		"traits": []any{
			map[string]any{"key": "DA_Trickshot19", "name": "Tirodiestro", "imageUrl": "https://x/t.svg", "description": "", "levels": []any{map[string]any{"count": 2, "description": "(2) A", "style": 2}, map[string]any{"count": 4, "description": "(4) B", "style": 3}}},
			map[string]any{"key": "DA_Juggernaut19", "name": "Coloso", "imageUrl": "https://x/j.svg", "levels": []any{}},
		},
		"items": []any{
			map[string]any{"key": "DA_InfinityEdge", "name": "Filo infinito", "imageUrl": "https://x/ie.png", "category": "core", "components": []any{"DA_Component_BFSword", "DA_Component_SparringGloves"},
				"componentItems": []any{map[string]any{"key": "DA_Component_BFSword", "name": "Espadón", "imageUrl": "https://x/bf.png"}}},
		},
	}
	data := map[string]any{
		"source": "v4", "filters": map[string]any{"region": "global", "window": 72},
		"generation": map[string]any{"artifactVersion": "set19-v18", "runId": "20261202T210933Z", "set": 19, "patch": "19.1"},
		"comps": []any{map[string]any{"id": "abc", "name": "Tirodiestro Vayne", "cost": 90, "teamCode": "x",
			"stats":  map[string]any{"tier": "OP", "avgPlacement": 3.89},
			"units":  []any{map[string]any{"champion": 0, "items": []any{0}, "star": 2, "isCore": true, "priority": 1}, map[string]any{"champion": 1, "items": []any{}, "star": 2}},
			"traits": []any{map[string]any{"count": 4, "style": 3, "trait": 0}}}},
	}
	row1, _ := json.Marshal([]any{"$", "main", nil, map[string]any{"children": []any{"$", "$L88", nil, map[string]any{"payload": map[string]any{"tables": tables, "value": data}}}}})
	stream := "83:" + string(row1) + "\n"
	esc, _ := json.Marshal(stream)
	return []byte(`<html><body><script>self.__next_f.push([1,` + string(esc) + `])</script></body></html>`)
}

func TestCompsV3Tables(t *testing.T) {
	list, _ := compsV2(v3Page(t))
	if len(list) != 1 {
		t.Fatalf("comps %d", len(list))
	}
	b, _ := json.Marshal(list[0])
	s := string(b)
	for _, want := range []string{`"key":"DA_Vayne19"`, `"DA_InfinityEdge"`, `"key":"DA_Trickshot19"`, `"name":"Vayne"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	r := parseRSC(v3Page(t))
	if g, _, _ := pageGeneration(r); num(g["set"]) != 19 {
		t.Fatal("generation")
	}
}

func TestStaticFromOPGGWhenNewerSet(t *testing.T) {
	page := v3Page(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "communitydragon"):
			w.Write([]byte(`{"items":[],"sets":{"18":{"name":"Set10","champions":[{"apiName":"DA_18_Ahri","name":"Ahri","cost":4,"traits":["X"]}],"traits":[]}}}`))
		case strings.Contains(r.URL.Path, "meta-trends/augments"):
			w.Write([]byte(`<html><script>self.__next_f.push([1,"5:{\"augs\":[{\"key\":\"DA_Annie19_HeroAugment\",\"apiName\":\"DA_Annie19_HeroAugment\",\"name\":\"Tibbers\",\"description\":\"d\",\"imageUrl\":\"https://c-tft-api.op.gg/img/set/19/tft-augment/gold.jpg\",\"tier\":\"gold\"}]}\n"])</script></html>`))
		case strings.HasSuffix(r.URL.Path, "meta-trends/item"):
			w.Write([]byte(`<html><script>self.__next_f.push([1,"7:{\"items\":[{\"key\":\"DA_Arcanist19_Emblem\",\"apiName\":\"DA_Arcanist19_Emblem\",\"name\":\"Emblema\",\"imageUrl\":\"https://x/e.svg\",\"description\":\"d\",\"category\":\"emblem\",\"compositions\":[\"DA_Component_FryingPan\",\"DA_Component_NeedlesslyLargeRod\"]}]}\n"])</script></html>`))
		case strings.Contains(r.URL.Path, "meta-trends/comps"):
			w.Write(page)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := &proxy{client: srv.Client(), cacheDir: t.TempDir(), mock: srv.URL}
	ts := &tftService{p: p}
	b, err := ts.produceStatic("es_mx", true)
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Set       int
		Champions []struct {
			APIName string
			Traits  []string
		}
		Traits []struct{ APIName, Desc string }
		Items  []struct {
			APIName     string
			Composition []string
		}
		Augments []struct{ APIName, Name string }
	}
	_ = json.Unmarshal(b, &st)
	if st.Set != 19 || len(st.Champions) != 2 || st.Champions[0].Traits[0] != "Tirodiestro" || len(st.Items) != 3 || len(st.Augments) != 1 {
		t.Fatalf("unexpected static: %s", b)
	}
	if !strings.Contains(st.Traits[0].Desc, "<row>A<row>B") {
		t.Fatalf("trait desc %q", st.Traits[0].Desc)
	}
}
