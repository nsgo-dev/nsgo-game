//go:build (darwin && !ios) || (linux && !android) || windows

package steamworks

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"
)

// callbackMsg mirrors Steamworks' CallbackMsg_t layout:
//
//	struct CallbackMsg_t {
//	    HSteamUser m_hSteamUser; // int32
//	    int        m_iCallback;  // int32
//	    uint8     *m_pubParam;   // pointer (8-byte aligned on 64-bit, 4-byte on 32-bit)
//	    int        m_cubParam;   // int32
//	};
type callbackMsg struct {
	steamUser int32
	callback  int32
	param     *byte
	paramSize int32
}

var (
	steamUtilsAccessors = []string{
		"SteamAPI_SteamUtils_v010",
		"SteamAPI_SteamUtils_v009",
		"SteamUtils",
	}
	steamUserAccessors = []string{
		"SteamAPI_SteamUser_v023",
		"SteamAPI_SteamUser_v022",
		"SteamAPI_SteamUser_v021",
		"SteamAPI_SteamUser_v020",
		"SteamAPI_SteamUser_v019",
		"SteamUser",
	}
	steamFriendsAccessors = []string{
		"SteamAPI_SteamFriends_v018",
		"SteamAPI_SteamFriends_v017",
		"SteamAPI_SteamFriends_v015",
		"SteamFriends",
	}
	steamUserStatsAccessors = []string{
		"SteamAPI_SteamUserStats_v013",
		"SteamAPI_SteamUserStats_v012",
		"SteamAPI_SteamUserStats_v011",
		"SteamUserStats",
	}
)

type desktopDriver struct {
	lib         *nativeLibrary
	initialized bool
	pipe        int32

	restartAppIfNecessary func(appID uint32) bool
	initFlat              func(outErrMsg *byte) int32
	initLegacy            func() bool
	shutdown              func()
	getHSteamPipe         func() int32

	manualDispatchInit             func()
	manualDispatchRunFrame         func(pipe int32)
	manualDispatchGetNextCallback  func(pipe int32, msg *callbackMsg) bool
	manualDispatchFreeLastCallback func(pipe int32)
	manualDispatchGetAPICallResult func(pipe int32, call uint64, callback *byte, size int32, expected int32, failed *bool) bool

	getUtils     func() uintptr
	getUser      func() uintptr
	getFriends   func() uintptr
	getUserStats func() uintptr

	getAppID                        func(self uintptr) uint32
	isSteamDeck                     func(self uintptr) bool
	isOverlayEnabled                func(self uintptr) bool
	showGamepadTextInput            func(self uintptr, inputMode, lineMode int32, desc *byte, charMax uint32, existing *byte) bool
	getEnteredTextLen               func(self uintptr) uint32
	getEnteredTextInput             func(self uintptr, pchText *byte, cchText uint32) bool
	showFloatingGamepadTextInput    func(self uintptr, mode, x, y, width, height int32) bool
	dismissFloatingGamepadTextInput func(self uintptr) bool
	getSteamID                      func(self uintptr) uint64
	getAuthTicketForWebAPI          func(self uintptr, identity *byte) uint32
	cancelAuthTicket                func(self uintptr, handle uint32)
	getPersonaName                  func(self uintptr) *byte
	getFriendPersonaName            func(self uintptr, steamIDFriend uint64) *byte
	setRichPresence                 func(self uintptr, key, value *byte) bool
	clearRichPresence               func(self uintptr)
	activateOverlay                 func(self uintptr, dialog *byte)
	activateOverlayToWebURL         func(self uintptr, url *byte, mode int32)

	requestCurrentStats           func(self uintptr) bool
	getStatInt32                  func(self uintptr, name *byte, data *int32) bool
	setStatInt32                  func(self uintptr, name *byte, data int32) bool
	getStatFloat                  func(self uintptr, name *byte, data *float32) bool
	setStatFloat                  func(self uintptr, name *byte, data float32) bool
	updateAvgRateStat             func(self uintptr, name *byte, countThisSession float32, sessionLength float64) bool
	getAchievement                func(self uintptr, name *byte, achieved *bool) bool
	setAchievement                func(self uintptr, name *byte) bool
	clearAchievement              func(self uintptr, name *byte) bool
	indicateAchievementProgress   func(self uintptr, name *byte, current, max uint32) bool
	storeStats                    func(self uintptr) bool
	findOrCreateLeaderboard       func(self uintptr, name *byte, sortMethod, displayType int32) uint64
	findLeaderboard               func(self uintptr, name *byte) uint64
	uploadLeaderboardScore        func(self uintptr, board uint64, method, score int32, details *int32, detailsCount int32) uint64
	downloadLeaderboardEntries    func(self uintptr, board uint64, request, rangeStart, rangeEnd int32) uint64
	getDownloadedLeaderboardEntry func(self uintptr, entries uint64, index int32, entry *byte, details *int32, detailsMax int32) bool

	steamInput desktopInput
}

func openPlatformDriver(opts Options) (Driver, error) {
	var (
		lib     *nativeLibrary
		lastErr error
	)
	for _, candidate := range libraryCandidates(opts.LibraryPath) {
		l, err := openNativeLibrary(candidate)
		if err == nil && l != nil {
			lib = l
			break
		}
		lastErr = err
	}
	if lib == nil {
		if lastErr != nil {
			return nil, fmt.Errorf("%w: could not load Steamworks library: %v", ErrUnavailable, lastErr)
		}
		return nil, ErrUnavailable
	}

	d := &desktopDriver{lib: lib}
	if err := d.bindCoreSymbols(); err != nil {
		_ = lib.close()
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return d, nil
}

func (d *desktopDriver) bindOptional(fnPtr any, names ...string) bool {
	for _, name := range names {
		if sym, err := d.lib.sym(name); err == nil && sym != 0 {
			purego.RegisterFunc(fnPtr, sym)
			return true
		}
	}
	return false
}

func (d *desktopDriver) bindRequired(fnPtr any, names ...string) error {
	if d.bindOptional(fnPtr, names...) {
		return nil
	}
	return fmt.Errorf("missing Steamworks symbol %v", names)
}

func (d *desktopDriver) bindCoreSymbols() error {
	d.bindOptional(&d.restartAppIfNecessary, "SteamAPI_RestartAppIfNecessary")
	hasFlat := d.bindOptional(&d.initFlat, "SteamAPI_InitFlat")
	hasLegacy := d.bindOptional(&d.initLegacy, "SteamAPI_Init")
	if !hasFlat && !hasLegacy {
		return fmt.Errorf("missing SteamAPI_InitFlat and SteamAPI_Init")
	}
	if err := d.bindRequired(&d.shutdown, "SteamAPI_Shutdown"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.getHSteamPipe, "SteamAPI_GetHSteamPipe"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.manualDispatchInit, "SteamAPI_ManualDispatch_Init"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.manualDispatchRunFrame, "SteamAPI_ManualDispatch_RunFrame"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.manualDispatchGetNextCallback, "SteamAPI_ManualDispatch_GetNextCallback"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.manualDispatchFreeLastCallback, "SteamAPI_ManualDispatch_FreeLastCallback"); err != nil {
		return err
	}
	if err := d.bindRequired(&d.manualDispatchGetAPICallResult, "SteamAPI_ManualDispatch_GetAPICallResult"); err != nil {
		return err
	}

	d.bindOptional(&d.getUtils, steamUtilsAccessors...)
	d.bindOptional(&d.getUser, steamUserAccessors...)
	d.bindOptional(&d.getFriends, steamFriendsAccessors...)
	d.bindOptional(&d.getUserStats, steamUserStatsAccessors...)

	d.bindOptional(&d.getAppID, "SteamAPI_ISteamUtils_GetAppID")
	d.bindOptional(&d.isSteamDeck, "SteamAPI_ISteamUtils_IsSteamRunningOnSteamDeck")
	d.bindOptional(&d.isOverlayEnabled, "SteamAPI_ISteamUtils_IsOverlayEnabled")
	d.bindOptional(&d.showGamepadTextInput, "SteamAPI_ISteamUtils_ShowGamepadTextInput")
	d.bindOptional(&d.getEnteredTextLen, "SteamAPI_ISteamUtils_GetEnteredGamepadTextLength")
	d.bindOptional(&d.getEnteredTextInput, "SteamAPI_ISteamUtils_GetEnteredGamepadTextInput")
	d.bindOptional(&d.showFloatingGamepadTextInput, "SteamAPI_ISteamUtils_ShowFloatingGamepadTextInput")
	d.bindOptional(&d.dismissFloatingGamepadTextInput, "SteamAPI_ISteamUtils_DismissFloatingGamepadTextInput")

	d.bindOptional(&d.getSteamID, "SteamAPI_ISteamUser_GetSteamID")
	d.bindOptional(&d.getAuthTicketForWebAPI, "SteamAPI_ISteamUser_GetAuthTicketForWebApi")
	d.bindOptional(&d.cancelAuthTicket, "SteamAPI_ISteamUser_CancelAuthTicket")

	d.bindOptional(&d.getPersonaName, "SteamAPI_ISteamFriends_GetPersonaName")
	d.bindOptional(&d.getFriendPersonaName, "SteamAPI_ISteamFriends_GetFriendPersonaName")
	d.bindOptional(&d.setRichPresence, "SteamAPI_ISteamFriends_SetRichPresence")
	d.bindOptional(&d.clearRichPresence, "SteamAPI_ISteamFriends_ClearRichPresence")
	d.bindOptional(&d.activateOverlay, "SteamAPI_ISteamFriends_ActivateGameOverlay")
	d.bindOptional(&d.activateOverlayToWebURL, "SteamAPI_ISteamFriends_ActivateGameOverlayToWebPage")

	d.bindOptional(&d.requestCurrentStats, "SteamAPI_ISteamUserStats_RequestCurrentStats")
	d.bindOptional(&d.getStatInt32, "SteamAPI_ISteamUserStats_GetStatInt32")
	d.bindOptional(&d.setStatInt32, "SteamAPI_ISteamUserStats_SetStatInt32")
	d.bindOptional(&d.getStatFloat, "SteamAPI_ISteamUserStats_GetStatFloat")
	d.bindOptional(&d.setStatFloat, "SteamAPI_ISteamUserStats_SetStatFloat")
	d.bindOptional(&d.updateAvgRateStat, "SteamAPI_ISteamUserStats_UpdateAvgRateStat")
	d.bindOptional(&d.getAchievement, "SteamAPI_ISteamUserStats_GetAchievement")
	d.bindOptional(&d.setAchievement, "SteamAPI_ISteamUserStats_SetAchievement")
	d.bindOptional(&d.clearAchievement, "SteamAPI_ISteamUserStats_ClearAchievement")
	d.bindOptional(&d.indicateAchievementProgress, "SteamAPI_ISteamUserStats_IndicateAchievementProgress")
	d.bindOptional(&d.storeStats, "SteamAPI_ISteamUserStats_StoreStats")
	d.bindOptional(&d.findOrCreateLeaderboard, "SteamAPI_ISteamUserStats_FindOrCreateLeaderboard")
	d.bindOptional(&d.findLeaderboard, "SteamAPI_ISteamUserStats_FindLeaderboard")
	d.bindOptional(&d.uploadLeaderboardScore, "SteamAPI_ISteamUserStats_UploadLeaderboardScore")
	d.bindOptional(&d.downloadLeaderboardEntries, "SteamAPI_ISteamUserStats_DownloadLeaderboardEntries")
	d.bindOptional(&d.getDownloadedLeaderboardEntry, "SteamAPI_ISteamUserStats_GetDownloadedLeaderboardEntry")
	d.bindInputSymbols()
	return nil
}

func (d *desktopDriver) RestartAppIfNecessary(appID uint32) bool {
	if d.restartAppIfNecessary == nil || appID == 0 {
		return false
	}
	return d.restartAppIfNecessary(appID)
}

func (d *desktopDriver) Init() (InitResult, string, error) {
	if d.initFlat != nil {
		var errBuf [1024]byte
		res := InitResult(d.initFlat(&errBuf[0]))
		runtime.KeepAlive(&errBuf)
		if res != InitOK {
			return res, cString(errBuf[:]), nil
		}
	} else if d.initLegacy != nil {
		if !d.initLegacy() {
			return InitFailedGeneric, "SteamAPI_Init returned false", nil
		}
	} else {
		return InitFailedGeneric, "", ErrUnavailable
	}

	d.initialized = true
	d.manualDispatchInit()
	d.pipe = d.getHSteamPipe()
	if d.pipe == 0 {
		d.shutdown()
		d.initialized = false
		return InitFailedGeneric, "SteamAPI_GetHSteamPipe returned 0", nil
	}
	// Pre-1.61 Steamworks SDKs require RequestCurrentStats before stat/achievement calls;
	// SDK 1.61+ (ISteamUserStats_v013) syncs stats before launch and removed the symbol.
	if d.requestCurrentStats != nil {
		if us := d.userStatsPtr(); us != 0 {
			d.requestCurrentStats(us)
		}
	}
	return InitOK, "", nil
}

func (d *desktopDriver) Shutdown() error {
	// ISteamInput is shut down before the API it belongs to.
	d.InputShutdown()
	if d.initialized && d.shutdown != nil {
		d.shutdown()
		d.initialized = false
		d.pipe = 0
	}
	if d.lib != nil {
		l := d.lib
		d.lib = nil
		return l.close()
	}
	return nil
}

func (d *desktopDriver) RunFrame() {
	if !d.initialized || d.pipe == 0 {
		return
	}
	d.manualDispatchRunFrame(d.pipe)
}

func (d *desktopDriver) NextCallback() (RawCallback, bool) {
	if !d.initialized || d.pipe == 0 {
		return RawCallback{}, false
	}
	var msg callbackMsg
	if !d.manualDispatchGetNextCallback(d.pipe, &msg) {
		return RawCallback{}, false
	}
	var data []byte
	if msg.param != nil && msg.paramSize > 0 {
		src := unsafe.Slice(msg.param, int(msg.paramSize))
		data = make([]byte, len(src))
		copy(data, src)
	}
	runtime.KeepAlive(&msg)
	return RawCallback{
		SteamUser:  msg.steamUser,
		CallbackID: msg.callback,
		Data:       data,
	}, true
}

func (d *desktopDriver) FreeLastCallback() {
	if !d.initialized || d.pipe == 0 {
		return
	}
	d.manualDispatchFreeLastCallback(d.pipe)
}

func (d *desktopDriver) GetAPICallResult(call uint64, expectedCallback int32, size int32) ([]byte, bool, bool) {
	if !d.initialized || d.pipe == 0 || size <= 0 {
		return nil, true, false
	}
	buf := make([]byte, size)
	var failed bool
	ok := d.manualDispatchGetAPICallResult(d.pipe, call, &buf[0], size, expectedCallback, &failed)
	runtime.KeepAlive(buf)
	if !ok {
		return nil, failed, false
	}
	return buf, failed, true
}

func (d *desktopDriver) utilsPtr() uintptr {
	if d.getUtils == nil {
		return 0
	}
	return d.getUtils()
}

func (d *desktopDriver) userPtr() uintptr {
	if d.getUser == nil {
		return 0
	}
	return d.getUser()
}

func (d *desktopDriver) friendsPtr() uintptr {
	if d.getFriends == nil {
		return 0
	}
	return d.getFriends()
}

func (d *desktopDriver) userStatsPtr() uintptr {
	if d.getUserStats == nil {
		return 0
	}
	return d.getUserStats()
}

var _ UserStatsDriver = (*desktopDriver)(nil)

func (d *desktopDriver) FriendPersonaName(steamID uint64) string {
	if d.getFriendPersonaName == nil || steamID == 0 {
		return ""
	}
	f := d.friendsPtr()
	if f == 0 {
		return ""
	}
	return readCStringPtr(d.getFriendPersonaName(f, steamID), 4096)
}

func (d *desktopDriver) GetStatInt(name string) (int32, bool) {
	if d.getStatInt32 == nil {
		return 0, false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0, false
	}
	c := cBytes(name)
	var v int32
	ok := d.getStatInt32(us, &c[0], &v)
	runtime.KeepAlive(c)
	return v, ok
}

func (d *desktopDriver) SetStatInt(name string, value int32) bool {
	if d.setStatInt32 == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.setStatInt32(us, &c[0], value)
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) GetStatFloat(name string) (float32, bool) {
	if d.getStatFloat == nil {
		return 0, false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0, false
	}
	c := cBytes(name)
	var v float32
	ok := d.getStatFloat(us, &c[0], &v)
	runtime.KeepAlive(c)
	return v, ok
}

func (d *desktopDriver) SetStatFloat(name string, value float32) bool {
	if d.setStatFloat == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.setStatFloat(us, &c[0], value)
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) UpdateAvgRateStat(name string, countThisSession float32, sessionLength float64) bool {
	if d.updateAvgRateStat == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.updateAvgRateStat(us, &c[0], countThisSession, sessionLength)
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) GetAchievement(name string) (bool, bool) {
	if d.getAchievement == nil {
		return false, false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false, false
	}
	c := cBytes(name)
	var achieved bool
	ok := d.getAchievement(us, &c[0], &achieved)
	runtime.KeepAlive(c)
	return achieved, ok
}

func (d *desktopDriver) SetAchievement(name string) bool {
	if d.setAchievement == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.setAchievement(us, &c[0])
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) ClearAchievement(name string) bool {
	if d.clearAchievement == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.clearAchievement(us, &c[0])
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) IndicateAchievementProgress(name string, current, max uint32) bool {
	if d.indicateAchievementProgress == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	c := cBytes(name)
	ok := d.indicateAchievementProgress(us, &c[0], current, max)
	runtime.KeepAlive(c)
	return ok
}

func (d *desktopDriver) StoreStats() bool {
	if d.storeStats == nil {
		return false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return false
	}
	return d.storeStats(us)
}

func (d *desktopDriver) FindOrCreateLeaderboard(name string, sort LeaderboardSort, display LeaderboardDisplay) uint64 {
	if d.findOrCreateLeaderboard == nil {
		return 0
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0
	}
	c := cBytes(name)
	call := d.findOrCreateLeaderboard(us, &c[0], int32(sort), int32(display))
	runtime.KeepAlive(c)
	return call
}

func (d *desktopDriver) FindLeaderboard(name string) uint64 {
	if d.findLeaderboard == nil {
		return 0
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0
	}
	c := cBytes(name)
	call := d.findLeaderboard(us, &c[0])
	runtime.KeepAlive(c)
	return call
}

func (d *desktopDriver) UploadLeaderboardScore(board LeaderboardHandle, method LeaderboardUploadMethod, score int32, details []int32) uint64 {
	if d.uploadLeaderboardScore == nil {
		return 0
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0
	}
	var detailsPtr *int32
	if len(details) > 0 {
		detailsPtr = &details[0]
	}
	call := d.uploadLeaderboardScore(us, uint64(board), int32(method), score, detailsPtr, int32(len(details)))
	runtime.KeepAlive(details)
	return call
}

func (d *desktopDriver) DownloadLeaderboardEntries(board LeaderboardHandle, request LeaderboardDataRequest, rangeStart, rangeEnd int32) uint64 {
	if d.downloadLeaderboardEntries == nil {
		return 0
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0
	}
	return d.downloadLeaderboardEntries(us, uint64(board), int32(request), rangeStart, rangeEnd)
}

func (d *desktopDriver) GetDownloadedLeaderboardEntry(entriesHandle uint64, index int32, maxDetails int32) (uint64, int32, int32, []int32, bool) {
	if d.getDownloadedLeaderboardEntry == nil {
		return 0, 0, 0, nil, false
	}
	us := d.userStatsPtr()
	if us == 0 {
		return 0, 0, 0, nil, false
	}
	var entryAligned [8]uint64
	entryBuf := unsafe.Slice((*byte)(unsafe.Pointer(&entryAligned[0])), 64)
	var detailsBuf [MaxLeaderboardDetails]int32
	var detailsPtr *int32
	if maxDetails < 0 {
		maxDetails = 0
	}
	if maxDetails > MaxLeaderboardDetails {
		maxDetails = MaxLeaderboardDetails
	}
	if maxDetails > 0 {
		detailsPtr = &detailsBuf[0]
	}
	ok := d.getDownloadedLeaderboardEntry(us, entriesHandle, index, &entryBuf[0], detailsPtr, maxDetails)
	runtime.KeepAlive(&entryAligned)
	runtime.KeepAlive(&detailsBuf)
	if !ok {
		return 0, 0, 0, nil, false
	}
	steamID := binary.LittleEndian.Uint64(entryBuf[0:8])
	rank := int32(binary.LittleEndian.Uint32(entryBuf[8:12]))
	score := int32(binary.LittleEndian.Uint32(entryBuf[12:16]))
	cDetails := int32(binary.LittleEndian.Uint32(entryBuf[16:20]))
	var details []int32
	if cDetails > 0 && maxDetails > 0 {
		if cDetails > maxDetails {
			cDetails = maxDetails
		}
		details = make([]int32, cDetails)
		copy(details, detailsBuf[:cDetails])
	}
	return steamID, rank, score, details, true
}

func (d *desktopDriver) AppID() uint32 {
	if d.getAppID == nil {
		return 0
	}
	u := d.utilsPtr()
	if u == 0 {
		return 0
	}
	return d.getAppID(u)
}

func (d *desktopDriver) SteamID() uint64 {
	if d.getSteamID == nil {
		return 0
	}
	u := d.userPtr()
	if u == 0 {
		return 0
	}
	return d.getSteamID(u)
}

func (d *desktopDriver) PersonaName() string {
	if d.getPersonaName == nil {
		return ""
	}
	f := d.friendsPtr()
	if f == 0 {
		return ""
	}
	return readCStringPtr(d.getPersonaName(f), 4096)
}

func (d *desktopDriver) RunningOnSteamDeck() bool {
	if d.isSteamDeck == nil {
		return false
	}
	u := d.utilsPtr()
	if u == 0 {
		return false
	}
	return d.isSteamDeck(u)
}

func (d *desktopDriver) OverlayEnabled() bool {
	if d.isOverlayEnabled == nil {
		return false
	}
	u := d.utilsPtr()
	if u == 0 {
		return false
	}
	return d.isOverlayEnabled(u)
}

func (d *desktopDriver) ActivateGameOverlay(dialog string) bool {
	if d.activateOverlay == nil {
		return false
	}
	f := d.friendsPtr()
	if f == 0 {
		return false
	}
	c := cBytes(dialog)
	d.activateOverlay(f, &c[0])
	runtime.KeepAlive(c)
	return true
}

func (d *desktopDriver) ActivateGameOverlayToWebPage(url string) bool {
	if d.activateOverlayToWebURL == nil {
		return false
	}
	f := d.friendsPtr()
	if f == 0 {
		return false
	}
	c := cBytes(url)
	// k_EActivateGameOverlayToWebPageMode_Default = 0
	d.activateOverlayToWebURL(f, &c[0], 0)
	runtime.KeepAlive(c)
	return true
}

func (d *desktopDriver) SetRichPresence(key, value string) bool {
	if d.setRichPresence == nil {
		return false
	}
	f := d.friendsPtr()
	if f == 0 {
		return false
	}
	ck := cBytes(key)
	cv := cBytes(value)
	ok := d.setRichPresence(f, &ck[0], &cv[0])
	runtime.KeepAlive(ck)
	runtime.KeepAlive(cv)
	return ok
}

func (d *desktopDriver) ClearRichPresence() {
	if d.clearRichPresence == nil {
		return
	}
	f := d.friendsPtr()
	if f == 0 {
		return
	}
	d.clearRichPresence(f)
}

func (d *desktopDriver) GetAuthTicketForWebAPI(identity string) uint32 {
	if d.getAuthTicketForWebAPI == nil {
		return 0
	}
	u := d.userPtr()
	if u == 0 {
		return 0
	}
	if identity == "" {
		return d.getAuthTicketForWebAPI(u, nil)
	}
	c := cBytes(identity)
	h := d.getAuthTicketForWebAPI(u, &c[0])
	runtime.KeepAlive(c)
	return h
}

func (d *desktopDriver) CancelAuthTicket(handle uint32) {
	if d.cancelAuthTicket == nil || handle == 0 {
		return
	}
	u := d.userPtr()
	if u == 0 {
		return
	}
	d.cancelAuthTicket(u, handle)
}

func (d *desktopDriver) ShowGamepadTextInput(desc, existing string, maxChars uint32, multiLine, password bool) bool {
	if d.showGamepadTextInput == nil {
		return false
	}
	u := d.utilsPtr()
	if u == 0 {
		return false
	}
	var inputMode, lineMode int32
	if password {
		inputMode = 1 // k_EGamepadTextInputModePassword
	}
	if multiLine {
		lineMode = 1 // k_EGamepadTextInputLineModeMultipleLines
	}
	cd := cBytes(desc)
	ce := cBytes(existing)
	ok := d.showGamepadTextInput(u, inputMode, lineMode, &cd[0], maxChars, &ce[0])
	runtime.KeepAlive(cd)
	runtime.KeepAlive(ce)
	return ok
}

func (d *desktopDriver) GetEnteredGamepadTextInput() (string, bool) {
	if d.getEnteredTextLen == nil || d.getEnteredTextInput == nil {
		return "", false
	}
	u := d.utilsPtr()
	if u == 0 {
		return "", false
	}
	n := d.getEnteredTextLen(u)
	if n == 0 {
		return "", true
	}
	buf := make([]byte, n)
	ok := d.getEnteredTextInput(u, &buf[0], n)
	runtime.KeepAlive(buf)
	if !ok {
		return "", false
	}
	return cString(buf), true
}

func (d *desktopDriver) ShowFloatingGamepadTextInput(mode FloatingTextInputMode, x, y, width, height int32) bool {
	if d.showFloatingGamepadTextInput == nil {
		return false
	}
	u := d.utilsPtr()
	if u == 0 {
		return false
	}
	return d.showFloatingGamepadTextInput(u, int32(mode), x, y, width, height)
}

func (d *desktopDriver) DismissFloatingGamepadTextInput() bool {
	if d.dismissFloatingGamepadTextInput == nil {
		return false
	}
	u := d.utilsPtr()
	if u == 0 {
		return false
	}
	return d.dismissFloatingGamepadTextInput(u)
}

func (d *desktopDriver) ResolveSymbol(names ...string) (uintptr, error) {
	if d.lib == nil {
		return 0, ErrClosed
	}
	var lastErr error
	for _, name := range names {
		sym, err := d.lib.sym(name)
		if err == nil && sym != 0 {
			return sym, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return 0, fmt.Errorf("%w: %v", ErrUnavailable, lastErr)
	}
	return 0, ErrUnavailable
}

func (d *desktopDriver) CallbackPack() int {
	return platformCallbackPack
}

func cBytes(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

func readCStringPtr(p *byte, maxLen int) string {
	if p == nil || maxLen <= 0 {
		return ""
	}
	buf := make([]byte, 0, 64)
	for i := range maxLen {
		b := *(*byte)(unsafe.Add(unsafe.Pointer(p), i))
		if b == 0 {
			break
		}
		buf = append(buf, b)
	}
	return string(buf)
}
