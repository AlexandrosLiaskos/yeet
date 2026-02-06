// yeet — a TUI for uninstalling Windows apps via winget.
// https://github.com/AlexandrosLiaskos/yeet
package main

import (
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ── Styles ──────────────────────────────────────────────────────

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1")).Padding(0, 1)
	selectedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	normalStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("7"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	idStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true)
	helpStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true)
	warnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	successStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
)

// ── Data ────────────────────────────────────────────────────────

type appEntry struct {
	Name    string
	ID      string
	Version string
	Source  string
}

// ── TUI State ───────────────────────────────────────────────────

type viewState int

const (
	stateBrowse viewState = iota
	stateConfirm
	stateUninstalling
)

type model struct {
	input    textinput.Model
	allApps  []appEntry
	filtered []appEntry
	cursor   int
	offset   int
	maxShow  int
	width    int
	height   int
	state    viewState
	message  string
	quitting bool
}

type yeetDoneMsg struct {
	name string
	err  error
	note string
}

func initialModel() model {
	ti := textinput.New()
	ti.Placeholder = "search apps · enter to yeet · esc to quit"
	ti.Focus()
	ti.CharLimit = 200
	ti.Width = 60

	apps := loadApps()

	return model{
		input:    ti,
		allApps:  apps,
		filtered: apps,
		maxShow:  15,
		state:    stateBrowse,
	}
}

// ── Load Apps ───────────────────────────────────────────────────

// loadApps fetches the installed app list from winget, filtering out ghost
// entries (stale registry keys whose uninstall paths no longer exist).
func loadApps() []appEntry {
	ghosts := findGhostNames()

	psCmd := `winget list --disable-interactivity 2>$null | ForEach-Object { $_ } | Out-String`
	raw, err := exec.Command("powershell", "-NoProfile", "-Command", psCmd).Output()
	if err != nil || len(raw) == 0 {
		return nil
	}

	lines := strings.Split(string(raw), "\n")
	var apps []appEntry
	var idCol, versionCol, availCol, sourceCol int
	foundHeader := false

	for _, line := range lines {
		if !foundHeader {
			if strings.Contains(line, "Name") && strings.Contains(line, "Id") && strings.Contains(line, "Version") {
				idCol = strings.Index(line, "Id")
				versionCol = strings.Index(line, "Version")
				availCol = strings.Index(line, "Available")
				sourceCol = strings.Index(line, "Source")
				foundHeader = true
			}
			continue
		}

		trimmed := strings.TrimSpace(line)
		if len(trimmed) == 0 || strings.Count(trimmed, "-") > len(trimmed)/2 {
			continue
		}
		if len(line) < idCol+2 {
			continue
		}

		endOfId := versionCol
		if endOfId <= idCol {
			endOfId = len(line)
		}

		name := strings.TrimSpace(sub(line, 0, idCol))
		id := strings.TrimSpace(sub(line, idCol, endOfId))
		version := ""
		source := ""

		if availCol > 0 {
			version = strings.TrimSpace(sub(line, versionCol, availCol))
		} else if sourceCol > 0 {
			version = strings.TrimSpace(sub(line, versionCol, sourceCol))
		} else {
			version = strings.TrimSpace(sub(line, versionCol, len(line)))
		}

		if sourceCol > 0 {
			source = strings.TrimSpace(sub(line, sourceCol, len(line)))
		}

		for _, ch := range []string{"…", "\u2026", "ΓÇª"} {
			name = strings.TrimSuffix(name, ch)
			id = strings.TrimSuffix(id, ch)
		}

		if name == "" || id == "" {
			continue
		}
		if _, ghost := ghosts[strings.ToLower(name)]; ghost {
			continue
		}

		apps = append(apps, appEntry{Name: name, ID: id, Version: version, Source: source})
	}

	sort.Slice(apps, func(i, j int) bool {
		return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name)
	})
	return apps
}

// ── Bubble Tea ──────────────────────────────────────────────────

func (m model) Init() tea.Cmd { return textinput.Blink }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.maxShow = max(m.height-8, 5)
		return m, nil

	case yeetDoneMsg:
		if msg.err != nil {
			m.message = "Failed to yeet " + msg.name + ": " + msg.err.Error()
		} else {
			m.message = "Yeeted: " + msg.name
			if msg.note != "" {
				m.message += " (" + msg.note + ")"
			}
			m.allApps = removeApp(m.allApps, msg.name)
			m.filtered = filterApps(m.allApps, m.input.Value())
			if m.cursor >= len(m.filtered) {
				m.cursor = max(len(m.filtered)-1, 0)
			}
		}
		m.state = stateBrowse
		m.input.Focus()
		return m, nil

	case tea.KeyMsg:
		switch m.state {
		case stateConfirm:
			if msg.String() == "y" || msg.String() == "Y" {
				app := m.filtered[m.cursor]
				m.state = stateUninstalling
				m.message = "Yeeting " + app.Name + "..."
				return m, doYeet(app)
			}
			m.state = stateBrowse
			m.input.Focus()
			return m, nil

		case stateUninstalling:
			return m, nil

		case stateBrowse:
			switch msg.Type {
			case tea.KeyEsc, tea.KeyCtrlC:
				m.quitting = true
				return m, tea.Quit
			case tea.KeyEnter:
				if len(m.filtered) > 0 && m.cursor < len(m.filtered) {
					m.state = stateConfirm
					m.input.Blur()
				}
				return m, nil
			case tea.KeyUp:
				if m.cursor > 0 {
					m.cursor--
					if m.cursor < m.offset {
						m.offset = m.cursor
					}
				}
				return m, nil
			case tea.KeyDown:
				if m.cursor < len(m.filtered)-1 {
					m.cursor++
					if m.cursor >= m.offset+m.maxShow {
						m.offset = m.cursor - m.maxShow + 1
					}
				}
				return m, nil
			}
		}
	}

	if m.state == stateBrowse {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.filtered = filterApps(m.allApps, m.input.Value())
		if m.cursor >= len(m.filtered) {
			m.cursor = max(len(m.filtered)-1, 0)
		}
		m.offset = 0
		return m, cmd
	}

	return m, nil
}

func (m model) View() string {
	if m.quitting {
		if m.message != "" {
			return dimStyle.Render("  "+m.message) + "\n"
		}
		return ""
	}

	var b strings.Builder
	b.WriteString(titleStyle.Render("⚡ yeet") + "\n")
	b.WriteString("  " + m.input.View() + "\n")

	if m.message != "" {
		style := dimStyle
		if strings.HasPrefix(m.message, "Failed") {
			style = warnStyle
		} else if strings.HasPrefix(m.message, "Yeeted") {
			style = successStyle
		}
		b.WriteString("  " + style.Render(m.message) + "\n")
	}
	b.WriteString("\n")

	if m.state == stateConfirm && m.cursor < len(m.filtered) {
		b.WriteString(warnStyle.Render("  Yeet "+m.filtered[m.cursor].Name+"?") + " [y/N] ")
		return b.String()
	}
	if m.state == stateUninstalling {
		b.WriteString(dimStyle.Render("  ⏳ yeeting...") + "\n")
		return b.String()
	}

	end := min(m.offset+m.maxShow, len(m.filtered))
	if m.offset > 0 {
		b.WriteString(dimStyle.Render("  ↑ more") + "\n")
	}
	for i := m.offset; i < end; i++ {
		app := m.filtered[i]
		ver := ""
		if app.Version != "" {
			ver = " " + dimStyle.Render(app.Version)
		}
		if i == m.cursor {
			b.WriteString(selectedStyle.Render("  ▸ "+app.Name) + ver + "\n")
			b.WriteString("    " + idStyle.Render(app.ID) + "\n")
		} else {
			b.WriteString(normalStyle.Render("    "+app.Name) + ver + "\n")
		}
	}
	if end < len(m.filtered) {
		b.WriteString(dimStyle.Render("  ↓ more") + "\n")
	}
	if len(m.filtered) == 0 {
		b.WriteString(dimStyle.Render("  no matches") + "\n")
	}

	b.WriteString("\n" + helpStyle.Render(fmt.Sprintf("  %d apps · ↑↓ navigate · enter yeet · esc quit", len(m.filtered))))
	return b.String()
}

// ── Uninstall Logic ─────────────────────────────────────────────

// doYeet handles the full uninstall lifecycle:
//  1. Kill running processes for the app
//  2. Standard winget uninstall by --id
//  3. Retry with --all-versions if multiple versions detected
//  4. Clean ghost registry entries on 0x800401f5
//  5. Fallback to --name if package ID not found (0x8a150016)
func doYeet(app appEntry) tea.Cmd {
	return func() tea.Msg {
		for _, proc := range guessProcessNames(app) {
			_ = exec.Command("taskkill", "/f", "/im", proc).Run()
		}

		args := []string{"uninstall", "--id", app.ID, "--silent", "--force", "--disable-interactivity"}
		out, err := exec.Command("winget", args...).CombinedOutput()
		output := string(out)

		if err != nil && strings.Contains(output, "Multiple versions") {
			args = append(args, "--all-versions")
			out, err = exec.Command("winget", args...).CombinedOutput()
			output = string(out)
			if err == nil {
				return yeetDoneMsg{name: app.Name, note: "removed all versions"}
			}
		}

		if err != nil && (strings.Contains(output, "0x800401f5") || strings.Contains(output, "Application not found")) {
			cleanGhostEntry(app)
			return yeetDoneMsg{name: app.Name, note: "cleaned ghost registry entry"}
		}

		if err != nil && (strings.Contains(output, "0x8a150016") || strings.Contains(output, "No installed package")) {
			args2 := []string{"uninstall", "--name", app.Name, "--silent", "--force", "--disable-interactivity", "--all-versions"}
			_, err2 := exec.Command("winget", args2...).CombinedOutput()
			if err2 != nil {
				return yeetDoneMsg{name: app.Name, err: fmt.Errorf("not found by ID or name")}
			}
			return yeetDoneMsg{name: app.Name, note: "matched by name"}
		}

		if err != nil {
			for _, l := range strings.Split(output, "\n") {
				lt := strings.TrimSpace(l)
				if strings.Contains(lt, "rror") || strings.Contains(lt, "0x") {
					return yeetDoneMsg{name: app.Name, err: fmt.Errorf("%s", lt)}
				}
			}
			return yeetDoneMsg{name: app.Name, err: err}
		}

		return yeetDoneMsg{name: app.Name}
	}
}

// ── Ghost Detection ─────────────────────────────────────────────

// findGhostNames scans the Windows registry for uninstall entries whose
// executable paths no longer exist on disk. Returns a set of lowercase
// display names to exclude from the app list.
func findGhostNames() map[string]struct{} {
	ghosts := make(map[string]struct{})
	script := `
$paths = @(
	'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*',
	'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*',
	'HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*'
)
foreach ($p in $paths) {
	Get-ItemProperty $p -ErrorAction SilentlyContinue | Where-Object {
		$_.DisplayName -and $_.UninstallString
	} | ForEach-Object {
		$u = $_.UninstallString -replace '"', '' -replace '\s+/.*', '' -replace '\s+--.*', ''
		$u = $u.Trim()
		if ($u -and -not $u.StartsWith('msiexec', [System.StringComparison]::OrdinalIgnoreCase) -and -not (Test-Path $u)) {
			$_.DisplayName
		}
	}
}
`
	out, err := exec.Command("powershell", "-NoProfile", "-Command", script).Output()
	if err != nil {
		return ghosts
	}
	for _, line := range strings.Split(string(out), "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			ghosts[strings.ToLower(name)] = struct{}{}
		}
	}
	return ghosts
}

// cleanGhostEntry removes stale uninstall registry keys matching the app's
// display name. Requires elevation for HKLM entries.
func cleanGhostEntry(app appEntry) {
	script := fmt.Sprintf(`
$paths = @(
	'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*',
	'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*',
	'HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\*'
)
foreach ($p in $paths) {
	Get-ItemProperty $p -ErrorAction SilentlyContinue |
		Where-Object { $_.DisplayName -eq '%s' } |
		ForEach-Object { Remove-Item $_.PSPath -Recurse -Force -ErrorAction SilentlyContinue }
}
`, strings.ReplaceAll(app.Name, "'", "''"))
	_ = exec.Command("powershell", "-NoProfile", "-Command", script).Run()
}

// ── Process Killing ─────────────────────────────────────────────

// knownProcesses maps lowercase app-name substrings to their process names.
// Extend this map for apps whose process name differs from the display name.
var knownProcesses = map[string][]string{
	"cursor":         {"Cursor.exe"},
	"spotify":        {"Spotify.exe"},
	"chrome":         {"chrome.exe"},
	"zen browser":    {"zen.exe"},
	"obsidian":       {"Obsidian.exe"},
	"discord":        {"Discord.exe"},
	"slack":          {"slack.exe"},
	"zoom":           {"Zoom.exe"},
	"anydesk":        {"AnyDesk.exe"},
	"stremio":        {"stremio.exe"},
	"vivaldi":        {"vivaldi.exe"},
	"flow launcher":  {"Flow.Launcher.exe"},
	"logi options+":  {"logioptionsplus_agent.exe", "logioptionsplus.exe", "LogiOverlay.exe"},
	"nordvpn":        {"NordVPN.exe", "nordvpn-service.exe"},
	"webex":          {"webex.exe", "CiscoCollabHost.exe"},
	"pycharm":        {"pycharm64.exe"},
	"android studio": {"studio64.exe"},
	"greenshot":      {"Greenshot.exe"},
	"powertoys":      {"PowerToys.exe", "PowerToys.Settings.exe"},
}

func guessProcessNames(app appEntry) []string {
	lower := strings.ToLower(app.Name)
	for key, procs := range knownProcesses {
		if strings.Contains(lower, key) {
			return procs
		}
	}
	return []string{strings.ReplaceAll(app.Name, " ", "") + ".exe"}
}

// ── Helpers ─────────────────────────────────────────────────────

func filterApps(apps []appEntry, query string) []appEntry {
	if query == "" {
		return apps
	}
	q := strings.ToLower(query)
	words := strings.Fields(q)
	var out []appEntry
	for _, app := range apps {
		hay := strings.ToLower(app.Name + " " + app.ID)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, app)
		}
	}
	return out
}

func removeApp(apps []appEntry, name string) []appEntry {
	out := make([]appEntry, 0, len(apps))
	for _, a := range apps {
		if a.Name != name {
			out = append(out, a)
		}
	}
	return out
}

func sub(s string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if start >= len(s) {
		return ""
	}
	if end > len(s) {
		end = len(s)
	}
	return s[start:end]
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ── Entry Point ─────────────────────────────────────────────────

func main() {
	p := tea.NewProgram(initialModel(), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "yeet: %v\n", err)
		os.Exit(1)
	}
}
