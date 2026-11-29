// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// The server's own source ships inside the binary so the assistant can read
// how any feature works and what each admin endpoint expects.
//
//go:embed *.go
var copilotSourceFS embed.FS

type copilotSourceFile struct {
	Name  string
	Lines []string
}

type copilotAPIRoute struct {
	Path    string   `json:"path"`
	Handler string   `json:"handler"`
	Methods []string `json:"methods,omitempty"`
	File    string   `json:"file,omitempty"`
	Line    int      `json:"line,omitempty"`
	Admin   bool     `json:"adminAuth"`
}

var (
	copilotSourceOnce   sync.Once
	copilotSourceFiles  []copilotSourceFile
	copilotSourceByName map[string]*copilotSourceFile
	copilotAPIRoutes    []copilotAPIRoute

	copilotRouteRe   = regexp.MustCompile(`HandleFunc\("(/api/[^"]*)",\s*(.+)\)\s*$`)
	copilotHandlerRe = regexp.MustCompile(`\.([A-Za-z0-9_]+)\)*(?:\.ServeHTTP)?\)*\s*$`)
	copilotMethodRe  = regexp.MustCompile(`http\.Method(Get|Post|Put|Patch|Delete)`)
)

func copilotLoadSource() {
	copilotSourceOnce.Do(func() {
		copilotSourceByName = map[string]*copilotSourceFile{}
		entries, _ := fs.ReadDir(copilotSourceFS, ".")
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			b, err := copilotSourceFS.ReadFile(e.Name())
			if err != nil {
				continue
			}
			copilotSourceFiles = append(copilotSourceFiles, copilotSourceFile{Name: e.Name(), Lines: strings.Split(string(b), "\n")})
		}
		for i := range copilotSourceFiles {
			copilotSourceByName[copilotSourceFiles[i].Name] = &copilotSourceFiles[i]
		}
		copilotAPIRoutes = copilotBuildAPIRoutes()
	})
}

// copilotFuncLocations maps method/function names to where they are defined.
func copilotFuncLocations() map[string][2]any {
	defRe := regexp.MustCompile(`^func (?:\([a-zA-Z_]+ \*?[A-Za-z0-9_]+\) )?([A-Za-z0-9_]+)\(`)
	out := map[string][2]any{}
	for _, f := range copilotSourceFiles {
		for i, line := range f.Lines {
			if m := defRe.FindStringSubmatch(line); m != nil {
				if _, seen := out[m[1]]; !seen {
					out[m[1]] = [2]any{f.Name, i + 1}
				}
			}
		}
	}
	return out
}

func copilotBuildAPIRoutes() []copilotAPIRoute {
	mainFile := copilotSourceByName["main.go"]
	if mainFile == nil {
		return nil
	}
	locs := copilotFuncLocations()
	routes := []copilotAPIRoute{}
	for _, line := range mainFile.Lines {
		m := copilotRouteRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		expr := strings.TrimSuffix(strings.TrimSpace(m[2]), ".ServeHTTP")
		route := copilotAPIRoute{Path: m[1], Admin: strings.Contains(expr, "Admin.") || strings.HasPrefix(m[1], "/api/admin/")}
		if hm := copilotHandlerRe.FindStringSubmatch(expr); hm != nil {
			route.Handler = hm[1]
		}
		if loc, ok := locs[route.Handler]; ok {
			route.File = loc[0].(string)
			route.Line = loc[1].(int)
			route.Methods = copilotHandlerMethods(route.File, route.Line)
		}
		routes = append(routes, route)
	}
	return routes
}

// copilotHandlerMethods scans a handler body for the HTTP methods it checks.
func copilotHandlerMethods(file string, line int) []string {
	f := copilotSourceByName[file]
	if f == nil {
		return nil
	}
	seen := map[string]bool{}
	for i := line; i < len(f.Lines) && i < line+400; i++ {
		l := f.Lines[i]
		if strings.HasPrefix(l, "func ") {
			break
		}
		for _, m := range copilotMethodRe.FindAllStringSubmatch(l, -1) {
			seen[strings.ToUpper(m[1])] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (admin *Admin) copilotToolFindAPI(argsJSON string) (string, error) {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	copilotLoadSource()
	limit := args.Limit
	if limit <= 0 || limit > 300 {
		limit = 60
	}
	tokens := copilotTokens(strings.ToLower(args.Query))
	type hit struct {
		r     copilotAPIRoute
		score int
	}
	hits := []hit{}
	for _, r := range copilotAPIRoutes {
		if copilotAPIPathDenied(r.Path) {
			continue
		}
		hay := strings.ToLower(r.Path + " " + r.Handler)
		score := 0
		for _, t := range tokens {
			if strings.Contains(hay, t) {
				score++
			}
		}
		if len(tokens) > 0 && score == 0 {
			continue
		}
		hits = append(hits, hit{r, score})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := []copilotAPIRoute{}
	for i := 0; i < len(hits) && i < limit; i++ {
		out = append(out, hits[i].r)
	}
	b, _ := json.Marshal(map[string]any{
		"routes": out,
		"count":  len(out),
		"total":  len(copilotAPIRoutes),
		"hint":   "Read the handler with read_code(file, line) to learn the exact request body and query parameters before calling it with call_api.",
	})
	return string(b), nil
}

func (admin *Admin) copilotToolSearchCode(argsJSON string) (string, error) {
	var args struct {
		Pattern string `json:"pattern"`
		File    string `json:"file"`
		Limit   int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.Pattern) == "" {
		return "", fmt.Errorf("pattern is required")
	}
	re, err := regexp.Compile("(?i)" + args.Pattern)
	if err != nil {
		re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(args.Pattern))
	}
	copilotLoadSource()
	limit := args.Limit
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	type match struct {
		File string `json:"file"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	matches := []match{}
	total := 0
	for _, f := range copilotSourceFiles {
		if args.File != "" && !strings.Contains(f.Name, args.File) {
			continue
		}
		for i, line := range f.Lines {
			if !re.MatchString(line) {
				continue
			}
			total++
			if len(matches) < limit {
				text := strings.TrimSpace(line)
				if len(text) > 240 {
					text = text[:240] + "…"
				}
				matches = append(matches, match{f.Name, i + 1, text})
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"matches": matches, "count": len(matches), "totalMatches": total})
	return string(b), nil
}

func (admin *Admin) copilotToolReadCode(argsJSON string) (string, error) {
	var args struct {
		File   string `json:"file"`
		Line   int    `json:"line"`
		Before int    `json:"before"`
		Lines  int    `json:"lines"`
		Symbol string `json:"symbol"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	copilotLoadSource()
	if args.Symbol != "" && args.File == "" {
		if loc, ok := copilotFuncLocations()[args.Symbol]; ok {
			args.File = loc[0].(string)
			args.Line = loc[1].(int)
		} else {
			return "", fmt.Errorf("symbol %q not found; use search_code", args.Symbol)
		}
	}
	if args.File == "" {
		names := make([]string, 0, len(copilotSourceFiles))
		for _, f := range copilotSourceFiles {
			names = append(names, f.Name)
		}
		b, _ := json.Marshal(map[string]any{"files": names, "count": len(names)})
		return string(b), nil
	}
	f := copilotSourceByName[args.File]
	if f == nil {
		return "", fmt.Errorf("file %q not found; call read_code without file to list files", args.File)
	}
	n := args.Lines
	if n <= 0 {
		n = 150
	}
	if n > 500 {
		n = 500
	}
	start := args.Line - args.Before
	if start < 1 {
		start = 1
	}
	end := start + n - 1
	if end > len(f.Lines) {
		end = len(f.Lines)
	}
	var sb strings.Builder
	for i := start; i <= end; i++ {
		fmt.Fprintf(&sb, "%d|%s\n", i, f.Lines[i-1])
	}
	b, _ := json.Marshal(map[string]any{
		"file":       f.Name,
		"startLine":  start,
		"endLine":    end,
		"totalLines": len(f.Lines),
		"code":       sb.String(),
	})
	return string(b), nil
}
