package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pollInterval  = 5 * time.Second
	flushEvery    = 60 * time.Second
	idleThreshold = 120 * time.Second
)

var (
	user32                   = windows.NewLazyDLL("user32.dll")
	kernel32                 = windows.NewLazyDLL("kernel32.dll")
	getForegroundWindow      = user32.NewProc("GetForegroundWindow")
	getWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	getWindowTextW           = user32.NewProc("GetWindowTextW")
	getLastInputInfo         = user32.NewProc("GetLastInputInfo")
	getTickCount             = kernel32.NewProc("GetTickCount")
)

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

type sample struct{ process, title string }

func activeWindow() (sample, error) {
	hwnd, _, _ := getForegroundWindow.Call()
	if hwnd == 0 {
		return sample{}, fmt.Errorf("no foreground window")
	}
	buf := make([]uint16, 512)
	getWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := windows.UTF16ToString(buf)

	var pid uint32
	getWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return sample{title: title}, fmt.Errorf("no pid")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return sample{title: title}, err
	}
	defer windows.CloseHandle(h)

	pbuf := make([]uint16, 1024)
	size := uint32(len(pbuf))
	if err := windows.QueryFullProcessImageName(h, 0, &pbuf[0], &size); err != nil {
		return sample{title: title}, err
	}
	return sample{
		process: filepath.Base(windows.UTF16ToString(pbuf[:size])),
		title:   title,
	}, nil
}

func idleSeconds() uint32 {
	var lii lastInputInfo
	lii.cbSize = uint32(unsafe.Sizeof(lii))
	getLastInputInfo.Call(uintptr(unsafe.Pointer(&lii)))
	tick, _, _ := getTickCount.Call()
	return (uint32(tick) - lii.dwTime) / 1000
}

type parser struct {
	suffix   string
	category string
	takeLast bool
}

var parsers = []parser{
	{" - Visual Studio Code", "Coding", true},
	{" - Visual Studio Code - Insiders", "Coding", true},
	{" - Cursor", "Coding", true},
	{" - GoLand", "Coding", true},
	{" - IntelliJ IDEA", "Coding", true},
	{" - PyCharm", "Coding", true},
	{" - WebStorm", "Coding", true},
	{" - Sublime Text", "Coding", true},
	{" - Google Chrome", "Browsing", false},
	{" - Microsoft Edge", "Browsing", false},
	{" - Mozilla Firefox", "Browsing", false},
	{" - Brave", "Browsing", false},
	{" - Discord", "Communication", false},
	{" - Slack", "Communication", false},
	{" - WhatsApp", "Communication", false},
	{" - Microsoft Teams", "Communication", false},
	{" - Claude", "AI", false},
	{" - ChatGPT", "AI", false},
	{" - Notion", "Writing", false},
	{" - Obsidian", "Writing", false},
}

var splitRe = regexp.MustCompile(` [-|–] `)

type registry struct {
	Projects map[string][]string `json:"projects"`
}

func registryFile() string {
	dir, _ := os.UserConfigDir()
	_ = os.MkdirAll(filepath.Join(dir, "tracker"), 0o755)
	return filepath.Join(dir, "tracker", "projects.json")
}

func loadRegistry() *registry {
	r := &registry{Projects: map[string][]string{}}
	if b, err := os.ReadFile(registryFile()); err == nil {
		_ = json.Unmarshal(b, r)
	}
	if r.Projects == nil {
		r.Projects = map[string][]string{}
	}
	return r
}

func (r *registry) save() error {
	b, _ := json.MarshalIndent(r, "", "  ")
	return os.WriteFile(registryFile(), b, 0o644)
}

func (r *registry) learn(name string) {
	if len(name) < 2 {
		return
	}
	if _, ok := r.Projects[name]; !ok {
		r.Projects[name] = []string{name}
		_ = r.save()
	}
}

func (r *registry) match(hay string) string {
	low := strings.ToLower(hay)
	for name, kws := range r.Projects {
		for _, kw := range kws {
			if strings.Contains(low, strings.ToLower(kw)) {
				return name
			}
		}
	}
	return ""
}

func extract(s sample, reg *registry) (category, subject, project string) {
	title := strings.TrimSpace(s.title)
	if title == "" {
		return "Other", s.process, ""
	}
	category, subject = "Other", title
	stripped := title
	for _, p := range parsers {
		if strings.HasSuffix(title, p.suffix) {
			stripped = strings.TrimSuffix(title, p.suffix)
			parts := splitRe.Split(stripped, -1)
			if p.takeLast {
				subject = strings.TrimSpace(parts[len(parts)-1])
				reg.learn(subject)
			} else {
				subject = strings.TrimSpace(parts[0])
			}
			category = p.category
			break
		}
	}
	project = reg.match(stripped)
	return
}

type daily struct {
	Categories map[string]map[string]int64 `json:"categories"`
	Projects   map[string]int64            `json:"projects"`
}

func dataFile() string {
	dir, _ := os.UserConfigDir()
	appDir := filepath.Join(dir, "tracker")
	_ = os.MkdirAll(appDir, 0o755)
	return filepath.Join(appDir, time.Now().Format("2006-01-02")+".json")
}

func load() (*daily, error) {
	d := &daily{
		Categories: map[string]map[string]int64{},
		Projects:   map[string]int64{},
	}
	b, err := os.ReadFile(dataFile())
	if os.IsNotExist(err) {
		return d, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, err
	}
	if d.Categories == nil {
		d.Categories = map[string]map[string]int64{}
	}
	if d.Projects == nil {
		d.Projects = map[string]int64{}
	}
	return d, nil
}

func (d *daily) add(cat, sub, proj string, secs int64) {
	if _, ok := d.Categories[cat]; !ok {
		d.Categories[cat] = map[string]int64{}
	}
	d.Categories[cat][sub] += secs
	if proj != "" {
		d.Projects[proj] += secs
	}
}

func save(d *daily) error {
	b, _ := json.MarshalIndent(d, "", "  ")
	return os.WriteFile(dataFile(), b, 0o644)
}

func cmdStart() error {
	d, err := load()
	if err != nil {
		return err
	}
	reg := loadRegistry()

	fmt.Println("[tracker] started - Ctrl+C to stop")
	fmt.Println("[tracker] data:    ", dataFile())
	fmt.Println("[tracker] projects:", registryFile())

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	poll := time.NewTicker(pollInterval)
	flush := time.NewTicker(flushEvery)
	defer poll.Stop()
	defer flush.Stop()

	lastKey := ""
	for {
		select {
		case <-poll.C:
			if time.Duration(idleSeconds())*time.Second >= idleThreshold {
				if lastKey != "IDLE" {
					fmt.Printf("[%s] (idle)\n", time.Now().Format("15:04:05"))
					lastKey = "IDLE"
				}
				continue
			}
			s, err := activeWindow()
			if err != nil {
				continue
			}
			cat, sub, proj := extract(s, reg)
			d.add(cat, sub, proj, int64(pollInterval.Seconds()))
			key := cat + "||" + sub + "||" + proj
			if key != lastKey {
				line := fmt.Sprintf("[%s] %-13s %s",
					time.Now().Format("15:04:05"), cat, truncate(sub, 50))
				if proj != "" {
					line += "  -> " + proj
				}
				fmt.Println(line)
				lastKey = key
			}
		case <-flush.C:
			_ = save(d)
		case <-stop:
			fmt.Println("\n[tracker] stopping, saving...")
			return save(d)
		}
	}
}

func fmtDur(s int64) string {
	h, m := s/3600, (s%3600)/60
	if h > 0 {
		return fmt.Sprintf("%dh %02dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "..."
}

func cmdReport() error {
	d, err := load()
	if err != nil {
		return err
	}
	fmt.Printf("Today - %s\n\n", time.Now().Format("2006-01-02"))

	if len(d.Projects) > 0 {
		fmt.Println("Projects (across all apps):")
		type row struct {
			name string
			secs int64
		}
		var rows []row
		for n, s := range d.Projects {
			rows = append(rows, row{n, s})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].secs > rows[j].secs })
		for _, r := range rows {
			fmt.Printf("  %-40s %s\n", r.name, fmtDur(r.secs))
		}
		fmt.Println()
	}

	fmt.Println("By app category:")
	type row struct {
		sub  string
		secs int64
	}
	catTotal := map[string]int64{}
	for cat, subs := range d.Categories {
		for _, s := range subs {
			catTotal[cat] += s
		}
	}
	cats := make([]string, 0, len(catTotal))
	for c := range catTotal {
		cats = append(cats, c)
	}
	sort.Slice(cats, func(i, j int) bool { return catTotal[cats[i]] > catTotal[cats[j]] })
	for _, c := range cats {
		fmt.Printf("  %s  (%s)\n", c, fmtDur(catTotal[c]))
		var rows []row
		for sub, secs := range d.Categories[c] {
			rows = append(rows, row{sub, secs})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].secs > rows[j].secs })
		for _, r := range rows {
			fmt.Printf("    %-45s %s\n", truncate(r.sub, 45), fmtDur(r.secs))
		}
	}
	return nil
}

func cmdProjects() error {
	reg := loadRegistry()
	if len(reg.Projects) == 0 {
		fmt.Println("(no projects yet - they'll be learned automatically from your editor)")
		return nil
	}
	names := make([]string, 0, len(reg.Projects))
	for n := range reg.Projects {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("  %-20s -> %s\n", n, strings.Join(reg.Projects[n], ", "))
	}
	return nil
}

func cmdProject(args []string) error {
	if len(args) < 2 {
		fmt.Println("usage: tracker project <add|rm> NAME [KEYWORDS...]")
		return nil
	}
	reg := loadRegistry()
	switch args[0] {
	case "add":
		name := args[1]
		kws := args[2:]
		if len(kws) == 0 {
			kws = []string{name}
		}
		reg.Projects[name] = append(reg.Projects[name], kws...)
		return reg.save()
	case "rm":
		delete(reg.Projects, args[1])
		return reg.save()
	}
	return fmt.Errorf("unknown subcommand: %s", args[0])
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("usage: tracker <start|report|projects|project|reset>")
		os.Exit(1)
	}
	var err error
	switch os.Args[1] {
	case "start":
		err = cmdStart()
	case "report":
		err = cmdReport()
	case "projects":
		err = cmdProjects()
	case "project":
		err = cmdProject(os.Args[2:])
	case "reset":
		err = os.Remove(dataFile())
	default:
		fmt.Println("usage: tracker <start|report|projects|project|reset>")
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
