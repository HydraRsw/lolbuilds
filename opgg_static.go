package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// New TFT sets: since the standalone TFT client (Set 19) the game data is no
// longer in League's files, so CommunityDragon can lag behind or never get it.
// OP.GG's comps page carries the current set's champions, traits and items as
// lookup tables, and its augments page the augments. When OP.GG is on a newer
// set than CommunityDragon, the app builds its static data from those pages.

var levelPrefixRe = regexp.MustCompile(`^\s*\(\d+\)\s*`)

func opggLangPath(lang string) string {
	if lang == "en_us" {
		return "en"
	}
	return "es"
}

// opggCurrentStatic returns static data built from OP.GG for lang, and the set number.
func (t *tftService) opggCurrentStatic(lang string, force bool) ([]byte, int, error) {
	b, err := t.p.cached("tft:opgg-static:v3:"+lang, 3*time.Hour, force, true, func() ([]byte, error) {
		return t.buildOpggStatic(lang)
	})
	if err != nil {
		return nil, 0, err
	}
	var head struct {
		Set int `json:"set"`
	}
	_ = json.Unmarshal(b, &head)
	return b, head.Set, nil
}

func (t *tftService) buildOpggStatic(lang string) ([]byte, error) {
	lp := opggLangPath(lang)
	al := map[string]string{"Accept": "text/html", "Accept-Language": map[string]string{"es": "es-MX,es;q=0.9", "en": "en-US,en;q=0.9"}[lp]}
	html, err := t.p.download("https://op.gg/"+lp+"/tft/meta-trends/comps", al)
	if err != nil {
		return nil, err
	}
	r := parseRSC(html)
	tb := r.findTables()
	gen, _, _ := pageGeneration(r)
	if tb == nil || gen == nil {
		return nil, fmt.Errorf("OP.GG tables not found")
	}
	set := int(num(gen["set"]))

	traitName := func(v any) string { return str(tb.at(tb.traits, v)["name"]) }

	type champOut struct {
		APIName string         `json:"apiName"`
		Name    string         `json:"name"`
		Cost    int            `json:"cost"`
		Traits  []string       `json:"traits"`
		Icon    string         `json:"icon"`
		Ability map[string]any `json:"ability"`
	}
	var champs []champOut
	for _, cv := range tb.champions {
		c := mapOf(r.val(cv))
		if c == nil || str(c["key"]) == "" {
			continue
		}
		var traits []string
		for _, tv := range asList(r.val(c["traits"])) {
			tr := mapOf(r.val(tv))
			n := traitName(tr["trait"])
			if n == "" {
				n = str(tr["name"])
			}
			if n != "" {
				traits = append(traits, n)
			}
		}
		ab := mapOf(r.val(c["ability"]))
		champs = append(champs, champOut{str(c["key"]), str(c["name"]), int(num(c["cost"])), traits, str(c["imageUrl"]),
			map[string]any{"name": str(ab["name"]), "desc": str(ab["description"]), "vars": map[string]any{}}})
	}

	// champions not used by any comp: from the page's champion search list
	have := map[string]bool{}
	for _, c := range champs {
		have[c.APIName] = true
	}
	var walk func(v any, depth int) bool
	walk = func(v any, depth int) bool {
		if depth > 40 {
			return false
		}
		switch x := v.(type) {
		case map[string]any:
			if list, ok := r.val(x["champions"]).([]any); ok && x["comps"] != nil && x["generation"] != nil {
				for _, cv := range list {
					c := mapOf(r.val(cv))
					k := str(c["key"])
					if !strings.HasPrefix(k, "DA_") && !strings.HasPrefix(k, "TFT") || have[k] || num(c["cost"]) <= 0 {
						continue
					}
					have[k] = true
					champs = append(champs, champOut{k, str(c["name"]), int(num(c["cost"])), []string{}, str(c["imageUrl"]), map[string]any{"name": "", "desc": "", "vars": map[string]any{}}})
				}
				return true
			}
			for _, c := range x {
				if walk(c, depth+1) {
					return true
				}
			}
		case []any:
			for _, c := range x {
				if walk(c, depth+1) {
					return true
				}
			}
		}
		return false
	}
	for _, row := range r {
		if walk(row, 0) {
			break
		}
	}

	type traitOut struct {
		APIName string `json:"apiName"`
		Name    string `json:"name"`
		Desc    string `json:"desc"`
		Icon    string `json:"icon"`
		Effects any    `json:"effects"`
	}
	var traits []traitOut
	for _, tv := range tb.traits {
		tr := mapOf(r.val(tv))
		if tr == nil || str(tr["key"]) == "" {
			continue
		}
		levels := asList(r.val(tr["levels"]))
		desc := str(tr["description"])
		var effects []map[string]any
		for i, lv := range levels {
			l := mapOf(r.val(lv))
			min := int(num(l["count"]))
			max := 25000
			if i+1 < len(levels) {
				max = int(num(mapOf(r.val(levels[i+1]))["count"])) - 1
			}
			effects = append(effects, map[string]any{"minUnits": min, "maxUnits": max, "style": num(l["style"]), "variables": map[string]any{}})
			desc += "<row>" + levelPrefixRe.ReplaceAllString(str(l["description"]), "")
		}
		traits = append(traits, traitOut{str(tr["key"]), str(tr["name"]), desc, str(tr["imageUrl"]), effects})
	}

	type itemOut struct {
		APIName     string   `json:"apiName"`
		Name        string   `json:"name"`
		Desc        string   `json:"desc"`
		Icon        string   `json:"icon"`
		Composition []string `json:"composition,omitempty"`
		Tags        []string `json:"tags,omitempty"`
	}
	var items []itemOut
	seen := map[string]bool{}
	addItem := func(m map[string]any) {
		k := str(m["key"])
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		var comp []string
		for _, c := range asList(r.val(m["components"])) {
			if s := str(r.val(c)); s != "" {
				comp = append(comp, s)
			}
		}
		var tags []string
		if c := str(m["category"]); c != "" {
			tags = []string{c}
		}
		items = append(items, itemOut{k, str(m["name"]), str(m["description"]), str(m["imageUrl"]), comp, tags})
	}
	for _, iv := range tb.items {
		it := mapOf(r.val(iv))
		if it == nil {
			continue
		}
		for _, cv := range asList(r.val(it["componentItems"])) {
			addItem(mapOf(r.val(cv)))
		}
		addItem(it)
	}

	// the items page lists every item of the set, emblems (Spatula / Frying Pan)
	// included, and every champion with its traits
	if ih, err := t.p.download("https://op.gg/"+lp+"/tft/meta-trends/item", al); err == nil {
		ir := parseRSC(ih)
		champIdx := map[string]int{}
		for i, c := range champs {
			champIdx[c.APIName] = i
		}
		var walk func(v any, depth int)
		walk = func(v any, depth int) {
			if depth > 40 {
				return
			}
			switch x := v.(type) {
			case map[string]any:
				k := str(x["apiName"])
				if k == "" {
					k = str(x["key"])
				}
				if k != "" && x["compositions"] != nil && str(x["name"]) != "" {
					var comp []string
					for _, c := range asList(ir.val(x["compositions"])) {
						if s := str(ir.val(c)); s != "" {
							comp = append(comp, s)
						}
					}
					var tags []string
					if c := str(x["category"]); c != "" {
						tags = []string{c}
					}
					desc := str(ir.val(x["description"]))
					if sd := str(x["statDescription"]); sd != "" {
						desc = sd + "<br>" + desc
					}
					if !seen[k] {
						seen[k] = true
						items = append(items, itemOut{k, str(x["name"]), desc, str(x["imageUrl"]), comp, tags})
					} else if len(comp) > 0 {
						for i := range items {
							if items[i].APIName == k && len(items[i].Composition) == 0 {
								items[i].Composition = comp
							}
						}
					}
				} else if k != "" && x["traits"] != nil && x["cost"] != nil && str(x["name"]) != "" {
					var traits []string
					for _, tv := range asList(ir.val(x["traits"])) {
						if n := str(mapOf(ir.val(tv))["name"]); n != "" {
							traits = append(traits, n)
						}
					}
					if i, ok := champIdx[k]; ok {
						if len(champs[i].Traits) == 0 {
							champs[i].Traits = traits
						}
					} else if len(traits) > 0 {
						if traits == nil {
							traits = []string{}
						}
						champIdx[k] = len(champs)
						champs = append(champs, champOut{k, str(x["name"]), int(num(x["cost"])), traits, str(x["imageUrl"]), map[string]any{"name": "", "desc": "", "vars": map[string]any{}}})
					}
				}
				for _, c := range x {
					walk(c, depth+1)
				}
			case []any:
				for _, c := range x {
					walk(c, depth+1)
				}
			}
		}
		for _, row := range ir {
			walk(row, 0)
		}
	}

	// augments page (names, descriptions, icons)
	type augOut struct {
		APIName string `json:"apiName"`
		Name    string `json:"name"`
		Desc    string `json:"desc"`
		Icon    string `json:"icon"`
		Tier    string `json:"tier,omitempty"`
	}
	var augs []augOut
	if ah, err := t.p.download("https://op.gg/"+lp+"/tft/meta-trends/augments", al); err == nil {
		ar := parseRSC(ah)
		got := map[string]bool{}
		var walk func(v any, depth int)
		walk = func(v any, depth int) {
			if depth > 40 {
				return
			}
			switch x := v.(type) {
			case map[string]any:
				k := str(x["apiName"])
				if k == "" {
					k = str(x["key"])
				}
				if k != "" && x["tier"] != nil && str(x["name"]) != "" && strings.Contains(str(x["imageUrl"]), "augment") && !got[k] {
					got[k] = true
					augs = append(augs, augOut{k, str(x["name"]), str(ar.val(x["description"])), str(x["imageUrl"]), str(x["tier"])})
				}
				for _, c := range x {
					walk(c, depth+1)
				}
			case []any:
				for _, c := range x {
					walk(c, depth+1)
				}
			}
		}
		for _, row := range ar {
			walk(row, 0)
		}
	}
	// Names in the game's own language: OP.GG's Spanish is Spain's; Riot's Data
	// Dragon has the set in es_MX (Latin America) and en_US.
	if dd := t.ddragonTFT(lang); dd != nil {
		oldTrait := map[string]string{}
		for i := range traits {
			if n := dd["tft-trait"][traits[i].APIName].Name; n != "" {
				oldTrait[traits[i].Name] = n
				traits[i].Name = n
			}
		}
		for i := range champs {
			if n := dd["tft-champion"][champs[i].APIName].Name; n != "" {
				champs[i].Name = n
			}
			for j, tn := range champs[i].Traits {
				if n, ok := oldTrait[tn]; ok {
					champs[i].Traits[j] = n
				}
			}
		}
		for i := range items {
			if n := dd["tft-item"][items[i].APIName].Name; n != "" {
				items[i].Name = n
			}
		}
		have := map[string]bool{}
		for i := range augs {
			have[augs[i].APIName] = true
			if e, ok := dd["tft-augments"][augs[i].APIName]; ok && e.Name != "" {
				augs[i].Name = e.Name
				if e.Desc != "" {
					augs[i].Desc = e.Desc
				}
			}
		}
		for id, e := range dd["tft-augments"] {
			if !have[id] && e.Name != "" && strings.Contains(id, fmt.Sprint(set)) {
				augs = append(augs, augOut{id, e.Name, e.Desc, e.Icon, ""})
			}
		}
	}
	return json.Marshal(map[string]any{
		"set": set, "setName": fmt.Sprintf("Set%d", set), "source": "op.gg",
		"champions": champs, "traits": traits, "items": items, "augments": augs,
	})
}

type ddEntry struct{ Name, Desc, Icon string }

// ddragonTFT reads Riot's Data Dragon TFT files (names per language) for lang
// (es_mx -> es_MX, en_us -> en_US). nil if unavailable.
func (t *tftService) ddragonTFT(lang string) map[string]map[string]ddEntry {
	loc := map[string]string{"es_mx": "es_MX", "en_us": "en_US"}[lang]
	if loc == "" {
		return nil
	}
	vb, err := t.p.download("https://ddragon.leagueoflegends.com/api/versions.json", nil)
	if err != nil {
		return nil
	}
	var versions []string
	if json.Unmarshal(vb, &versions) != nil || len(versions) == 0 {
		return nil
	}
	v := versions[0]
	out := map[string]map[string]ddEntry{}
	for _, f := range []string{"tft-champion", "tft-trait", "tft-item", "tft-augments"} {
		b, err := t.p.download("https://ddragon.leagueoflegends.com/cdn/"+v+"/data/"+loc+"/"+f+".json", nil)
		if err != nil {
			continue
		}
		var doc struct {
			Data map[string]struct {
				ID, Name, Description string
				Image                 struct{ Full, Group string }
			}
		}
		if json.Unmarshal(b, &doc) != nil {
			continue
		}
		m := map[string]ddEntry{}
		for _, e := range doc.Data {
			icon := ""
			if e.Image.Full != "" {
				icon = "https://ddragon.leagueoflegends.com/cdn/" + v + "/img/" + e.Image.Group + "/" + e.Image.Full
			}
			m[e.ID] = ddEntry{e.Name, e.Description, icon}
		}
		out[f] = m
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
