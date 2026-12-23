package main

import (
	"embed"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"nox/core"
	"nox/provision"
	"nox/tunnel"
)

//go:embed assets/nox-icon.png
var iconFS embed.FS

var profileNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,48}$`)

type noxTheme struct{ fyne.Theme }

func (t noxTheme) Color(name fyne.ThemeColorName, variant fyne.ThemeVariant) color.Color {
	if name == theme.ColorNamePrimary {
		return color.NRGBA{R: 139, G: 124, B: 255, A: 255}
	}
	if name == theme.ColorNameBackground && variant == theme.VariantDark {
		return color.NRGBA{R: 14, G: 16, B: 22, A: 255}
	}
	return t.Theme.Color(name, variant)
}

type orbButton struct {
	widget.BaseWidget
	state  string
	onTap  func()
	circle *canvas.Circle
	label  *canvas.Text
}

func newOrbButton(onTap func()) *orbButton {
	o := &orbButton{state: "stopped", onTap: onTap}
	o.circle = canvas.NewCircle(color.NRGBA{R: 47, G: 49, B: 59, A: 255})
	o.circle.StrokeColor = color.NRGBA{R: 90, G: 92, B: 105, A: 255}
	o.circle.StrokeWidth = 3
	o.label = canvas.NewText("⏻", color.NRGBA{R: 225, G: 226, B: 232, A: 255})
	o.label.TextSize = 48
	o.label.Alignment = fyne.TextAlignCenter
	o.ExtendBaseWidget(o)
	return o
}

func (o *orbButton) Tapped(*fyne.PointEvent) {
	if o.onTap != nil {
		o.onTap()
	}
}
func (o *orbButton) MinSize() fyne.Size { return fyne.NewSize(142, 142) }
func (o *orbButton) CreateRenderer() fyne.WidgetRenderer {
	return &orbRenderer{orb: o, objects: []fyne.CanvasObject{o.circle, o.label}}
}
func (o *orbButton) SetState(state string) {
	o.state = state
	switch state {
	case "connected":
		o.circle.FillColor = color.NRGBA{R: 27, G: 91, B: 69, A: 255}
		o.circle.StrokeColor = color.NRGBA{R: 64, G: 210, B: 151, A: 255}
		o.label.Color = color.NRGBA{R: 125, G: 245, B: 190, A: 255}
	case "connecting":
		o.circle.FillColor = color.NRGBA{R: 74, G: 63, B: 34, A: 255}
		o.circle.StrokeColor = color.NRGBA{R: 237, G: 187, B: 82, A: 255}
		o.label.Color = color.NRGBA{R: 255, G: 218, B: 139, A: 255}
	case "error":
		o.circle.FillColor = color.NRGBA{R: 91, G: 39, B: 45, A: 255}
		o.circle.StrokeColor = color.NRGBA{R: 226, G: 91, B: 105, A: 255}
		o.label.Color = color.NRGBA{R: 255, G: 155, B: 164, A: 255}
	default:
		o.circle.FillColor = color.NRGBA{R: 39, G: 41, B: 50, A: 255}
		o.circle.StrokeColor = color.NRGBA{R: 91, G: 94, B: 108, A: 255}
		o.label.Color = color.NRGBA{R: 225, G: 226, B: 232, A: 255}
	}
	canvas.Refresh(o.circle)
	canvas.Refresh(o.label)
}

type orbRenderer struct {
	orb     *orbButton
	objects []fyne.CanvasObject
}

func (r *orbRenderer) Layout(size fyne.Size) {
	r.orb.circle.Resize(size)
	r.orb.label.Resize(size)
}
func (r *orbRenderer) MinSize() fyne.Size { return fyne.NewSize(142, 142) }
func (r *orbRenderer) Refresh() {
	canvas.Refresh(r.orb.circle)
	canvas.Refresh(r.orb.label)
}
func (r *orbRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *orbRenderer) Destroy()                     {}

type Desktop struct {
	app fyne.App
	win fyne.Window

	mu      sync.Mutex
	engine  *core.Engine
	profile *core.Profile
	tun     *tunnel.Manager
	loopEnd chan struct{}

	profileSelect  *widget.Select
	routingSelect  *widget.Select
	linkEntry      *widget.Entry
	statusLabel    *widget.Label
	detailLabel    *widget.Label
	transportLabel *widget.Label
	proxyLabel     *widget.Label
	upLabel        *widget.Label
	downLabel      *widget.Label
	orb            *orbButton
	connectButton  *widget.Button
	tunToggle      *widget.Check
	tunStatusLabel *widget.Label
	tunAvailable   bool

	hostEntry     *widget.Entry
	portEntry     *widget.Entry
	userEntry     *widget.Entry
	passwordEntry *widget.Entry
	keyEntry      *widget.Entry
	installLog    *widget.Entry
	installButton *widget.Button
	installResult *widget.Label
}

func main() {
	a := app.NewWithID("dev.nox.desktop.v3")
	a.Settings().SetTheme(noxTheme{Theme: theme.DarkTheme()})
	iconBytes, _ := iconFS.ReadFile("assets/nox-icon.png")
	a.SetIcon(fyne.NewStaticResource("nox-icon.png", iconBytes))
	d := &Desktop{app: a, loopEnd: make(chan struct{})}
	d.win = a.NewWindow("NOX")
	d.win.Resize(fyne.NewSize(820, 720))
	d.win.SetContent(d.buildUI())
	d.win.SetCloseIntercept(func() { d.stopEngine(); d.win.Close() })
	d.refreshProfiles()
	go d.statusLoop()
	d.win.ShowAndRun()
	d.stopEngine()
	close(d.loopEnd)
}

func (d *Desktop) buildUI() fyne.CanvasObject {
	tabs := container.NewAppTabs(
		container.NewTabItem("Подключение", d.buildConnectTab()),
		container.NewTabItem("Установка сервера", d.buildInstallTab()),
	)
	tabs.SetTabLocation(container.TabLocationTop)
	brand := container.NewHBox(
		widget.NewLabelWithStyle("NOX", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel(" · secure network client"),
	)
	return container.NewBorder(
		container.NewPadded(container.NewVBox(brand, widget.NewSeparator())),
		container.NewPadded(widget.NewLabel("NOX 3.0 · development preview")),
		nil, nil,
		container.NewPadded(tabs),
	)
}

func (d *Desktop) buildConnectTab() fyne.CanvasObject {
	d.profileSelect = widget.NewSelect(nil, func(name string) {
		p, err := d.loadProfile(name)
		if err != nil {
			d.setStatus("Ошибка профиля: " + err.Error())
			return
		}
		d.mu.Lock()
		d.profile = p
		d.mu.Unlock()
		if p != nil {
			d.routingSelect.SetSelected(routingLabel(p.Routing.Mode))
		}
	})
	d.profileSelect.PlaceHolder = "Выберите сервер"
	d.routingSelect = widget.NewSelect([]string{"Умная маршрутизация", "Весь трафик через VPN", "Без VPN"}, nil)
	d.routingSelect.SetSelected("Умная маршрутизация")
	d.linkEntry = widget.NewEntry()
	d.linkEntry.SetPlaceHolder("Вставьте ссылку nox://...")
	importButton := widget.NewButton("Импортировать профиль", d.importLink)

	d.statusLabel = widget.NewLabelWithStyle("Отключено", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	d.detailLabel = widget.NewLabel("Выберите сервер и нажмите подключение")
	d.detailLabel.Alignment = fyne.TextAlignCenter
	d.transportLabel = widget.NewLabel("Транспорт  —")
	d.proxyLabel = widget.NewLabel("Прокси      127.0.0.1:1080")
	d.upLabel = widget.NewLabel("↑ 0 B")
	d.downLabel = widget.NewLabel("↓ 0 B")
	d.orb = newOrbButton(d.toggleConnection)
	d.connectButton = widget.NewButton("Подключиться", d.toggleConnection)
	d.connectButton.Importance = widget.HighImportance
	d.tunToggle = widget.NewCheck("Системный VPN (TUN)", nil)
	d.tunToggle.SetChecked(false)
	d.tunStatusLabel = widget.NewLabel("Режим прокси: приложения подключаются к 127.0.0.1:1080")
	d.tunAvailable = runtime.GOOS == "linux" || runtime.GOOS == "windows"
	if !d.tunAvailable {
		d.tunToggle.Disable()
		d.tunStatusLabel.SetText("Системный TUN пока недоступен на этой платформе.")
	} else if runtime.GOOS == "windows" {
		d.tunStatusLabel.SetText("Windows TUN: требуется подтверждение UAC. Wintun runtime входит в комплект NOX.")
	}
	d.tunToggle.OnChanged = func(enabled bool) {
		if enabled {
			if runtime.GOOS == "windows" {
				d.tunStatusLabel.SetText("TUN: системный трафик Windows будет направляться через NOX. Нужны права администратора.")
			} else {
				d.tunStatusLabel.SetText("TUN: системный TCP/UDP трафик будет направляться через NOX. Нужны права администратора и tun2socks.")
			}
		} else {
			d.tunStatusLabel.SetText("Режим прокси: приложения подключаются к 127.0.0.1:1080")
		}
	}

	hero := container.NewVBox(
		container.NewCenter(d.orb),
		container.NewCenter(d.statusLabel),
		container.NewCenter(d.detailLabel),
		container.NewCenter(d.connectButton),
	)
	stats := container.NewGridWithColumns(2,
		widget.NewCard("Сессия", "", container.NewVBox(d.transportLabel, d.proxyLabel)),
		widget.NewCard("Трафик", "", container.NewVBox(d.upLabel, d.downLabel)),
	)
	profileArea := container.NewVBox(widget.NewLabel("Профиль сервера"), d.profileSelect, widget.NewLabel("Маршрутизация доменов"), d.routingSelect)
	importArea := container.NewVBox(d.linkEntry, importButton)
	importFold := widget.NewAccordion(widget.NewAccordionItem("Добавить сервер по ссылке", importArea))
	importFold.MultiOpen = false
	modeCard := widget.NewCard("Режим подключения", "Прокси или системный туннель", container.NewVBox(d.tunToggle, d.tunStatusLabel))
	return container.NewVScroll(container.NewVBox(
		container.NewPadded(hero),
		stats,
		widget.NewCard("Сервер", "Выберите сохранённый профиль", profileArea),
		modeCard,
		importFold,
		widget.NewLabel("NOX 3.0 preview · QUIC/TLS · WebSocket/TLS · TUN"),
	))
}

func (d *Desktop) buildInstallTab() fyne.CanvasObject {
	d.hostEntry = widget.NewEntry()
	d.hostEntry.SetPlaceHolder("IP или домен VPS")
	d.userEntry = widget.NewEntry()
	d.userEntry.SetText("root")
	d.portEntry = widget.NewEntry()
	d.portEntry.SetText("22")
	d.passwordEntry = widget.NewPasswordEntry()
	d.passwordEntry.SetPlaceHolder("Пароль root")
	d.keyEntry = widget.NewEntry()
	d.keyEntry.SetPlaceHolder("Путь к SSH-ключу (необязательно)")
	keyBrowse := widget.NewButton("Обзор", func() {
		dialog.ShowFileOpen(func(r fyne.URIReadCloser, err error) {
			if err != nil {
				dialog.ShowError(err, d.win)
				return
			}
			if r == nil {
				return
			}
			path := r.URI().Path()
			_ = r.Close()
			d.keyEntry.SetText(path)
		}, d.win)
	})
	d.installLog = widget.NewMultiLineEntry()
	d.installLog.SetMinRowsVisible(5)
	d.installLog.Wrapping = fyne.TextWrapWord
	d.installLog.Disable()
	d.installResult = widget.NewLabel("Введите доступ к VPS. Остальные параметры NOX настроит автоматически.")
	d.installButton = widget.NewButton("Установить NOX на сервер", d.installServer)
	d.installButton.Importance = widget.HighImportance

	advanced := widget.NewAccordion(widget.NewAccordionItem("Дополнительно · SSH-порт, пользователь и ключ", container.NewVBox(
		widget.NewLabel("SSH-порт"), d.portEntry,
		widget.NewLabel("SSH-пользователь"), d.userEntry,
		widget.NewLabel("Приватный ключ вместо пароля"), container.NewBorder(nil, nil, nil, keyBrowse, d.keyEntry),
	)))
	advanced.MultiOpen = false
	form := container.NewVBox(
		widget.NewLabel("Хост"), d.hostEntry,
		widget.NewLabel("Пароль root"), d.passwordEntry,
		advanced,
		d.installButton,
		d.installResult,
		widget.NewLabel("Ход установки"), d.installLog,
	)
	return container.NewVScroll(container.NewVBox(
		widget.NewLabelWithStyle("Установка NOX на VPS", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("Укажи IP и пароль root. NOX установит сервер, настроит systemd и создаст профиль подключения."),
		widget.NewCard("Данные сервера", "SSH fingerprint будет показан до передачи пароля", form),
	))
}

func (d *Desktop) refreshProfiles() {
	dir, err := core.ProfilesDir()
	if err != nil {
		d.setStatus(err.Error())
		return
	}
	_ = os.MkdirAll(dir, 0700)
	entries, err := os.ReadDir(dir)
	if err != nil {
		d.setStatus(err.Error())
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		names = append(names, strings.TrimSuffix(e.Name(), ".json"))
	}
	d.profileSelect.Options = names
	if len(names) > 0 {
		selected, found := d.profileSelect.Selected, false
		for _, n := range names {
			if n == selected {
				found = true
				break
			}
		}
		if !found {
			d.profileSelect.SetSelected(names[0])
		} else {
			d.profileSelect.Refresh()
		}
	} else {
		d.profileSelect.SetSelected("")
		d.profileSelect.Refresh()
	}
}

func (d *Desktop) loadProfile(name string) (*core.Profile, error) {
	if !profileNameRE.MatchString(name) {
		return nil, errors.New("некорректное имя профиля")
	}
	dir, err := core.ProfilesDir()
	if err != nil {
		return nil, err
	}
	return core.LoadProfile(filepath.Join(dir, name+".json"))
}

func (d *Desktop) importLink() {
	p, err := core.ParseLink(strings.TrimSpace(d.linkEntry.Text))
	if err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	if p.Name == "" {
		p.Name = "nox-server"
	}
	if !profileNameRE.MatchString(p.Name) {
		dialog.ShowError(errors.New("некорректное имя профиля"), d.win)
		return
	}
	dir, err := core.ProfilesDir()
	if err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	if err = p.Save(filepath.Join(dir, p.Name+".json")); err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	d.linkEntry.SetText("")
	d.refreshProfiles()
	d.profileSelect.SetSelected(p.Name)
	d.setStatus("Профиль добавлен: " + p.Name)
}

func (d *Desktop) toggleConnection() {
	d.mu.Lock()
	engine := d.engine
	d.mu.Unlock()
	if engine != nil {
		state := engine.Status().State
		d.stopEngine()
		if state == "error" || state == "stopped" {
			d.connect()
		}
		return
	}
	d.connect()
}

func (d *Desktop) connect() {
	name := d.profileSelect.Selected
	if name == "" {
		dialog.ShowInformation("Нет сервера", "Сначала импортируйте ссылку или установите VPS.", d.win)
		return
	}
	p, err := d.loadProfile(name)
	if err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	mode := routingMode(d.routingSelect.Selected)
	p.Routing.Mode = mode
	dir, err := core.ProfilesDir()
	if err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	if err = p.Save(filepath.Join(dir, name+".json")); err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	d.stopEngine()
	engine := core.NewEngine(p)
	if err := engine.Start("127.0.0.1:1080"); err != nil {
		dialog.ShowError(err, d.win)
		return
	}
	d.mu.Lock()
	d.engine, d.profile = engine, p
	d.mu.Unlock()
	if d.tunToggle != nil && d.tunToggle.Checked {
		tunManager := tunnel.New()
		var bypass []string
		for _, transport := range p.Transports {
			if transport.Host != "" {
				bypass = append(bypass, transport.Host)
			}
			if transport.Type == "wss" {
				bypass = append(bypass, transport.Domain)
			}
		}
		if err := tunManager.Start(p.Server, "127.0.0.1:1080", bypass...); err != nil {
			engine.Stop()
			d.mu.Lock()
			d.engine = nil
			d.mu.Unlock()
			d.tunToggle.SetChecked(false)
			d.tunToggle.Enable()
			dialog.ShowError(err, d.win)
			return
		}
		d.mu.Lock()
		d.tun = tunManager
		d.mu.Unlock()
	}
	d.setStatus("Подключение к " + p.Server + "…")
}

func (d *Desktop) stopEngine() {
	d.mu.Lock()
	engine := d.engine
	tunManager := d.tun
	d.engine = nil
	d.tun = nil
	d.mu.Unlock()
	if tunManager != nil {
		_ = tunManager.Stop()
	}
	if engine != nil {
		engine.Stop()
	}
	if d.tunAvailable && d.tunToggle != nil {
		d.tunToggle.Enable()
	}
	d.setStatus("Отключено")
}

func (d *Desktop) statusLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-d.loopEnd:
			return
		case <-ticker.C:
		}
		d.mu.Lock()
		engine := d.engine
		tunActive := d.tun != nil
		d.mu.Unlock()
		if engine == nil {
			continue
		}
		s := engine.Status()
		fyne.Do(func() {
			d.statusLabel.SetText(stateRu(s.State))
			detail := statusError(s.Error)
			if tunActive && s.State == "connected" {
				detail = "Системный VPN активен · TUN"
			}
			d.detailLabel.SetText(detail)
			d.transportLabel.SetText("Транспорт  " + dash(s.Transport))
			d.proxyLabel.SetText("SOCKS5     " + dash(s.Listen))
			d.upLabel.SetText("↑ " + formatBytes(s.Up))
			d.downLabel.SetText("↓ " + formatBytes(s.Down))
			d.orb.SetState(s.State)
			if s.State == "connected" {
				d.connectButton.SetText("Отключиться")
			} else {
				d.connectButton.SetText("Подключиться")
			}
			if d.tunAvailable {
				if s.State == "connected" || s.State == "connecting" {
					d.tunToggle.Disable()
				} else {
					d.tunToggle.Enable()
				}
			}
		})
	}
}

func (d *Desktop) setStatus(s string) {
	if d.statusLabel == nil {
		return
	}
	fyne.Do(func() {
		d.statusLabel.SetText(s)
		d.detailLabel.SetText("")
		if d.orb != nil {
			d.orb.SetState("stopped")
		}
		if d.connectButton != nil {
			d.connectButton.SetText("Подключиться")
		}
	})
}

func (d *Desktop) installServer() {
	host := strings.TrimSpace(d.hostEntry.Text)
	if host == "" {
		dialog.ShowInformation("Не указан сервер", "Введите IP или домен VPS.", d.win)
		return
	}
	port, err := strconv.Atoi(strings.TrimSpace(d.portEntry.Text))
	if err != nil || port < 1 || port > 65535 {
		dialog.ShowError(errors.New("SSH-порт должен быть от 1 до 65535"), d.win)
		return
	}
	user := strings.TrimSpace(d.userEntry.Text)
	if user == "" {
		user = "root"
	}
	password, keyFile := d.passwordEntry.Text, strings.TrimSpace(d.keyEntry.Text)
	if password == "" && keyFile == "" {
		dialog.ShowError(errors.New("укажи пароль root или SSH-ключ в дополнительных настройках"), d.win)
		return
	}
	d.installButton.Disable()
	d.appendInstallLog("Проверяю SSH fingerprint…")
	go func() {
		fp, probeErr := provision.ProbeHostKey(host, port)
		if probeErr != nil {
			fyne.Do(func() { d.installButton.Enable(); dialog.ShowError(fmt.Errorf("SSH fingerprint: %w", probeErr), d.win) })
			return
		}
		fyne.Do(func() {
			dialog.NewConfirm("Проверь SSH fingerprint", "Убедись, что это ключ твоего VPS:\n\n"+fp+"\n\nПродолжить установку?", func(ok bool) {
				if !ok {
					d.installButton.Enable()
					d.appendInstallLog("Установка отменена.")
					return
				}
				d.runProvision(host, port, user, fp, password, keyFile)
			}, d.win).Show()
		})
	}()
}

func (d *Desktop) runProvision(host string, port int, user, fingerprint, password, keyFile string) {
	d.appendInstallLog("Fingerprint подтверждён. Устанавливаю сервер…")
	go func() {
		bin, cleanup, err := extractServerBinary()
		if err != nil {
			fyne.Do(func() { d.installButton.Enable(); dialog.ShowError(err, d.win) })
			return
		}
		defer cleanup()
		opts := provision.Options{Host: host, Port: port, User: user, Password: password, KeyFile: keyFile,
			HostKeySHA256: fingerprint, Name: safeProfileName(host), Binary: bin, Hop: "20000-30000"}
		profile, runErr := provision.Run(opts, func(format string, args ...any) { d.appendInstallLog(fmt.Sprintf(format, args...)) })
		fyne.Do(func() {
			d.installButton.Enable()
			if runErr != nil {
				d.installResult.SetText("Не удалось установить: " + runErr.Error())
				dialog.ShowError(runErr, d.win)
				return
			}
			d.installResult.SetText("Сервер установлен · " + profile.Server)
			d.appendInstallLog("Ссылка подключения: " + profile.Link())
			d.refreshProfiles()
			d.profileSelect.SetSelected(profile.Name)
			dialog.ShowInformation("NOX установлен", "Сервер готов. Профиль добавлен в список подключений.", d.win)
		})
	}()
}

func safeProfileName(host string) string {
	n := strings.NewReplacer(":", "-", "/", "-", " ", "-").Replace(host)
	if !profileNameRE.MatchString(n) {
		return "nox-server"
	}
	return n
}

func (d *Desktop) appendInstallLog(line string) {
	if d.installLog == nil {
		return
	}
	fyne.Do(func() {
		current := d.installLog.Text
		if current != "" {
			current += "\n"
		}
		d.installLog.SetText(current + line)
	})
}

func extractServerBinary() (string, func(), error) {
	var candidates []string
	if p := strings.TrimSpace(os.Getenv("NOX_SERVER_BINARY")); p != "" {
		candidates = append(candidates, p)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(dir, "nox-linux"), filepath.Join(dir, "bin", "nox-linux"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "bin", "nox-linux"), filepath.Join(cwd, "nox-linux"))
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, func() {}, nil
		}
	}
	return "", nil, fmt.Errorf("не найден серверный бинарник Linux amd64; соберите его командой make build-server и положите рядом с приложением как nox-linux")
}

func stateRu(s string) string {
	switch s {
	case "connected":
		return "Подключено"
	case "connecting":
		return "Подключение…"
	case "error":
		return "Ошибка соединения"
	default:
		return "Отключено"
	}
}
func statusError(s string) string {
	if s == "" {
		return "Нажмите на круг, чтобы управлять подключением"
	}
	return s
}
func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	units := "KMGTPE"
	if exp >= len(units) {
		exp = len(units) - 1
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), units[exp])
}

func routingLabel(mode string) string {
	switch mode {
	case "global": return "Весь трафик через VPN"
	case "direct": return "Без VPN"
	default: return "Умная маршрутизация"
	}
}

func routingMode(label string) string {
	switch label {
	case "Весь трафик через VPN": return "global"
	case "Без VPN": return "direct"
	default: return "smart"
	}
}
