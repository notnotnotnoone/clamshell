package proc

// All names are lower case without ".exe".

// shellHosts start unrelated apps, so a process tree ends below them.
var shellHosts = nameSet(`explorer wininit services svchost userinit csrss smss winlogon system sihost
	runtimebroker taskhostw dllhost applicationframehost`)

// coreNames can never be frozen, whatever the config says or wherever they live.
var coreNames = nameSet(`idle registry dwm lsass lsaiso ngciso fontdrvhost audiodg conhost wmiprvse ctfmon spoolsv
	searchhost startmenuexperiencehost shellexperiencehost textinputhost lockapp logonui`)

var crashHelpers = nameSet(`crashpad_handler crashhelper crashreporter werfault werfaultsecure`)

// launchers are left running because freezing a hotkey or shell hook stalls the desktop, but
// what they start (a browser opened by a hotkey) is an app of its own.
var launchers = nameSet(`hotkeyp raycast keypirinha listary everything espanso kanata wox ueli launchy ditto
	sharex rainmeter lively wallpaper32 wallpaper64 startallbackcfg windhawk translucenttb fences komorebi glazewm
	spokenly`)

var launcherPrefixes = []string{"autohotkey", "powertoys", "flow.launcher", "start11", "start menu ", "overwolf"}

// installRoots are the folders, on any drive, that installers and game stores use.
var installRoots = []string{`\program files\`, `\program files (x86)\`, `\windowsapps\`, `\steam\`, `\steamlibrary\`,
	`\epic games\`, `\gog games\`, `\xboxgames\`, `\riot games\`, `\ea games\`}

// guard protects a whole app tree: if any member matches, nothing in the tree is touched.
type guard struct {
	why      string
	names    map[string]bool
	prefixes []string
	contains []string // in the exe name
	paths    []string // in the full path
}

var guards = []guard{
	{
		why: "terminal or shell",
		names: nameSet(`cmd powershell powershell_ise pwsh bash sh zsh fish nu wsl wslhost wslg windowsterminal wt openconsole
			mintty putty kitty conemu conemu64 conemuc conemuc64 cmder warp wezterm wezterm-gui wezterm-mux-server alacritty
			tabby hyper wave rio ghostty contour extraterm fluentterminal mobaxterm securecrt xshell termius winscp`),
	},
	{
		why: "developer tool",
		names: nameSet(`devenv idea idea64 pycharm pycharm64 webstorm webstorm64 goland goland64 clion clion64 rider rider64
			phpstorm phpstorm64 rubymine rubymine64 rustrover rustrover64 datagrip datagrip64 studio64 fleet sublime_text
			positron githubdesktop gitkraken robloxstudio robloxstudiobeta unity unrealeditor blender figma figma_agent
			postman insomnia laragon xampp-control`),
		prefixes: []string{"godot", "jetbrains", "roblox studio"},
		paths: []string{`\jetbrains\`, `\microsoft visual studio\`, `\windows kits\`, `\android\sdk\`, `\node_modules\`,
			`\ms-playwright`, `\puppeteer\`, `\.cargo\`, `\.rustup\`, `\.cache\`, `\target\debug\`, `\target\release\`,
			`\bin\debug\`, `\bin\release\`, `\win-unpacked\`},
	},
	{
		why:      "script runtime",
		names:    nameSet(`pyw javaw`),
		prefixes: []string{"pythonw"},
	},
	{
		why:   "call or recording",
		names: nameSet(`zoom cpthost ms-teams teams voovmeetingapp wemeetapp obs64 obs32 medal medalencoder`),
	},
	{
		why:      "driver or input helper",
		names:    nameSet(`tabtip chsime chtime jpnime imebroker lghub lghub_agent lghub_system_tray voicemeeter esrv`),
		prefixes: []string{"razer", "surface", "logi", "voicemeeter", "steelseries", "corsair", "icue"},
		contains: []string{"pinyin", "sogou"},
		paths: []string{`\razer\`, `\intel\`, `\nvidia corporation\`, `\amd\`, `\realtek\`, `\synaptics\`, `\dolby\`,
			`\logi\`, `\logitech\`, `\microsoft gameinput\`, `\microsoft.surface`},
	},
	{
		why: "network or VPN client",
		names: nameSet(`letspro wireguard tailscale tailscaled tailscale-ipn warp-svc warp-cli pia-client mullvad windscribe
			tunnelbear hsscp clash mihomo v2rayn xray sing-box nekoray nekobox hiddify karing netch proxifier fiddler
			charles mitmproxy zerotier-one zerotier_desktop_ui hamachi-2-ui forticlient pangpa zsatray netbird netbird-ui
			psiphon3 lantern outline astrill trojan glasswire simplewall portmaster cloudflared ngrok frpc surfshark
			adguard csc_ui`),
		prefixes: []string{"cloudflare", "zerotier", "forti", "nordlynx", "nordsec"},
		contains: []string{"vpn", "clash", "v2ray", "shadowsocks", "wireguard", "proxy"},
		paths:    []string{`\letsvpn`, `\cloudflare\`, `\nordvpn\`, `\protonvpn\`, `\proton\vpn\`},
	},
	{
		why:      "container or virtual machine",
		names:    nameSet(`dockerd vpnkit vmmem vmmemwsl vmwp podman vboxsvc vboxheadless virtualbox virtualboxvm vmplayer hd-player`),
		prefixes: []string{"docker", "com.docker", "rancher", "podman", "vmware", "qemu", "wsl", "orbstack"},
	},
	{
		why:      "local model server",
		names:    nameSet(`ollama lms jan koboldcpp gpt4all text-generation-launcher msty comfyui`),
		prefixes: []string{"ollama", "lm studio", "llama", "vllm", "comfyui"},
	},
	{
		why:      "file sync",
		names:    nameSet(`googledrivefs onedrive filecoauth dropbox box megasync nextcloud syncthing synctrayzor pcloud`),
		prefixes: []string{"onedrive", "icloud", "dropbox", "box."},
		paths:    []string{`\microsoft\onedrive\`, `\google\drive file stream\`},
	},
	{
		why: "remote access",
		names: nameSet(`anydesk rustdesk parsecd sunshine apollo remoting_host nxplayer nxserver winvnc tvnserver vncserver
			deskflow barrier synergy kdeconnectd duet mstsc`),
		prefixes: []string{"teamviewer", "spacedesk", "splashtop", "vncserver", "screenconnect"},
	},
	{
		why: "security software",
		names: nameSet(`securityhealthsystray mbam mbamtray avastui avgui egui bdagent avp mcuicnt sophosui keepass keepassxc
			bitwarden pageant gpg-agent protonpass kleopatra`),
		prefixes: []string{"1password"}, // agents sign git commits through these key agents
		paths: []string{`\windows defender\`, `\malwarebytes\`, `\avast software\`, `\bitdefender\`, `\eset\`,
			`\norton`, `\mcafee\`, `\kaspersky lab\`, `\sophos\`, `\avg\`, `\crowdstrike\`, `\sentinelone\`},
	},
	{
		why:      "installer, updater or temporary program",
		contains: []string{"update", "setup", "install"},
		paths:    []string{`\appdata\local\temp\`},
	},
}

// fragilePrefixes are apps that misbehave after a suspend, so they are slowed down instead.
// Prefixes also catch helpers that lost their parent, such as DiscordSystemHelper.
var fragilePrefixes = []string{"slack", "discord", "vesktop", "spotify"}
