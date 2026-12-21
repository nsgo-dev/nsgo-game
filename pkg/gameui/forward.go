package gameui

import (
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// AboutPanel is [gamewidget.AboutPanel].
type AboutPanel = gamewidget.AboutPanel

// AboutPanelConfig is [gamewidget.AboutPanelConfig].
type AboutPanelConfig = gamewidget.AboutPanelConfig

// AccessibleNode is [gamewidget.AccessibleNode].
type AccessibleNode = gamewidget.AccessibleNode

// AccessibleRole is [gamewidget.AccessibleRole].
type AccessibleRole = gamewidget.AccessibleRole

// AgeGateMode is [gamewidget.AgeGateMode].
type AgeGateMode = gamewidget.AgeGateMode

// AgeGateScreen is [gamewidget.AgeGateScreen].
type AgeGateScreen = gamewidget.AgeGateScreen

// AgeGateScreenConfig is [gamewidget.AgeGateScreenConfig].
type AgeGateScreenConfig = gamewidget.AgeGateScreenConfig

// AgeGateText is [gamewidget.AgeGateText].
type AgeGateText = gamewidget.AgeGateText

// Align is [gamewidget.Align].
type Align = gamewidget.Align

// AnchorOverlay is [gamewidget.AnchorOverlay].
type AnchorOverlay = gamewidget.AnchorOverlay

// AnchoredItem is [gamewidget.AnchoredItem].
type AnchoredItem = gamewidget.AnchoredItem

// AspectBox is [gamewidget.AspectBox].
type AspectBox = gamewidget.AspectBox

// AspectStretch is [gamewidget.AspectStretch].
type AspectStretch = gamewidget.AspectStretch

// BackdropEffect is [gamewidget.BackdropEffect].
type BackdropEffect = gamewidget.BackdropEffect

// BackdropFallback is [gamewidget.BackdropFallback].
type BackdropFallback = gamewidget.BackdropFallback

// BackdropOverlay is [gamewidget.BackdropOverlay].
type BackdropOverlay = gamewidget.BackdropOverlay

// BackdropRegion is [gamewidget.BackdropRegion].
type BackdropRegion = gamewidget.BackdropRegion

// Bindings is [gamewidget.Bindings].
type Bindings = gamewidget.Bindings

// BoxShadow is [gamewidget.BoxShadow].
type BoxShadow = gamewidget.BoxShadow

// BuiltScreen is [gamewidget.BuiltScreen].
type BuiltScreen = gamewidget.BuiltScreen

// Button is [gamewidget.Button].
type Button = gamewidget.Button

// CADPAAgeRating is [gamewidget.CADPAAgeRating].
type CADPAAgeRating = gamewidget.CADPAAgeRating

// CanvasQuitConfirmation is [gamewidget.CanvasQuitConfirmation].
type CanvasQuitConfirmation = gamewidget.CanvasQuitConfirmation

// CanvasQuitConfirmationOptions is [gamewidget.CanvasQuitConfirmationOptions].
type CanvasQuitConfirmationOptions = gamewidget.CanvasQuitConfirmationOptions

// CaptionPreviewLine is [gamewidget.CaptionPreviewLine].
type CaptionPreviewLine = gamewidget.CaptionPreviewLine

// CaptionPreviewState is [gamewidget.CaptionPreviewState].
type CaptionPreviewState = gamewidget.CaptionPreviewState

// ColorButton is [gamewidget.ColorButton].
type ColorButton = gamewidget.ColorButton

// ColorPicker is [gamewidget.ColorPicker].
type ColorPicker = gamewidget.ColorPicker

// ColorPickerPart is [gamewidget.ColorPickerPart].
type ColorPickerPart = gamewidget.ColorPickerPart

// ColorRect is [gamewidget.ColorRect].
type ColorRect = gamewidget.ColorRect

// ConsentScreen is [gamewidget.ConsentScreen].
type ConsentScreen = gamewidget.ConsentScreen

// ConsentScreenConfig is [gamewidget.ConsentScreenConfig].
type ConsentScreenConfig = gamewidget.ConsentScreenConfig

// ConsentSettingsConfig is [gamewidget.ConsentSettingsConfig].
type ConsentSettingsConfig = gamewidget.ConsentSettingsConfig

// ConsentSettingsSection is [gamewidget.ConsentSettingsSection].
type ConsentSettingsSection = gamewidget.ConsentSettingsSection

// ConsentText is [gamewidget.ConsentText].
type ConsentText = gamewidget.ConsentText

// Container is [gamewidget.Container].
type Container = gamewidget.Container

// ControllerReconnectConfig is [gamewidget.ControllerReconnectConfig].
type ControllerReconnectConfig = gamewidget.ControllerReconnectConfig

// CornerRadii is [gamewidget.CornerRadii].
type CornerRadii = gamewidget.CornerRadii

// CreditEntry is [gamewidget.CreditEntry].
type CreditEntry = gamewidget.CreditEntry

// CreditPerson is [gamewidget.CreditPerson].
type CreditPerson = gamewidget.CreditPerson

// Credits is [gamewidget.Credits].
type Credits = gamewidget.Credits

// CreditsFile is [gamewidget.CreditsFile].
type CreditsFile = gamewidget.CreditsFile

// CreditsOverlayConfig is [gamewidget.CreditsOverlayConfig].
type CreditsOverlayConfig = gamewidget.CreditsOverlayConfig

// CreditsOverlayView is [gamewidget.CreditsOverlayView].
type CreditsOverlayView = gamewidget.CreditsOverlayView

// CreditsScreen is [gamewidget.CreditsScreen].
type CreditsScreen = gamewidget.CreditsScreen

// CreditsScreenConfig is [gamewidget.CreditsScreenConfig].
type CreditsScreenConfig = gamewidget.CreditsScreenConfig

// CreditsText is [gamewidget.CreditsText].
type CreditsText = gamewidget.CreditsText

// Custom is [gamewidget.Custom].
type Custom = gamewidget.Custom

// CustomContainer is [gamewidget.CustomContainer].
type CustomContainer = gamewidget.CustomContainer

// CustomWidget is [gamewidget.CustomWidget].
type CustomWidget = gamewidget.CustomWidget

// DeviceClass is [gamewidget.DeviceClass].
type DeviceClass = gamewidget.DeviceClass

// DeviceProfile is [gamewidget.DeviceProfile].
type DeviceProfile = gamewidget.DeviceProfile

// DragSource is [gamewidget.DragSource].
type DragSource = gamewidget.DragSource

// DragState is [gamewidget.DragState].
type DragState = gamewidget.DragState

// DropTarget is [gamewidget.DropTarget].
type DropTarget = gamewidget.DropTarget

// Dropdown is [gamewidget.Dropdown].
type Dropdown = gamewidget.Dropdown

// FillMode is [gamewidget.FillMode].
type FillMode = gamewidget.FillMode

// FirstLaunchSettings is [gamewidget.FirstLaunchSettings].
type FirstLaunchSettings = gamewidget.FirstLaunchSettings

// FirstLaunchSettingsConfig is [gamewidget.FirstLaunchSettingsConfig].
type FirstLaunchSettingsConfig = gamewidget.FirstLaunchSettingsConfig

// FirstLaunchSettingsText is [gamewidget.FirstLaunchSettingsText].
type FirstLaunchSettingsText = gamewidget.FirstLaunchSettingsText

// Flow is [gamewidget.Flow].
type Flow = gamewidget.Flow

// FocusManager is [gamewidget.FocusManager].
type FocusManager = gamewidget.FocusManager

// FocusRingStyle is [gamewidget.FocusRingStyle].
type FocusRingStyle = gamewidget.FocusRingStyle

// Focusable is [gamewidget.Focusable].
type Focusable = gamewidget.Focusable

// FrameDrawer is [gamewidget.FrameDrawer].
type FrameDrawer = gamewidget.FrameDrawer

// Grid is [gamewidget.Grid].
type Grid = gamewidget.Grid

// HBox is [gamewidget.HBox].
type HBox = gamewidget.HBox

// HealthAdvisoryConfig is [gamewidget.HealthAdvisoryConfig].
type HealthAdvisoryConfig = gamewidget.HealthAdvisoryConfig

// HealthAdvisoryDisclosure is [gamewidget.HealthAdvisoryDisclosure].
type HealthAdvisoryDisclosure = gamewidget.HealthAdvisoryDisclosure

// HealthAdvisoryScreen is [gamewidget.HealthAdvisoryScreen].
type HealthAdvisoryScreen = gamewidget.HealthAdvisoryScreen

// HitTester is [gamewidget.HitTester].
type HitTester = gamewidget.HitTester

// Image is [gamewidget.Image].
type Image = gamewidget.Image

// ImageProgress is [gamewidget.ImageProgress].
type ImageProgress = gamewidget.ImageProgress

// ImageScale is [gamewidget.ImageScale].
type ImageScale = gamewidget.ImageScale

// Justify is [gamewidget.Justify].
type Justify = gamewidget.Justify

// KeyboardKind is [gamewidget.KeyboardKind].
type KeyboardKind = gamewidget.KeyboardKind

// Label is [gamewidget.Label].
type Label = gamewidget.Label

// Layer is [gamewidget.Layer].
type Layer = gamewidget.Layer

// LayerClip is [gamewidget.LayerClip].
type LayerClip = gamewidget.LayerClip

// LayerOptions is [gamewidget.LayerOptions].
type LayerOptions = gamewidget.LayerOptions

// Layers is [gamewidget.Layers].
type Layers = gamewidget.Layers

// LevelSelect is [gamewidget.LevelSelect].
type LevelSelect = gamewidget.LevelSelect

// LevelSelectItem is [gamewidget.LevelSelectItem].
type LevelSelectItem = gamewidget.LevelSelectItem

// LevelState is [gamewidget.LevelState].
type LevelState = gamewidget.LevelState

// List is [gamewidget.List].
type List = gamewidget.List

// MeasureContext is [gamewidget.MeasureContext].
type MeasureContext = gamewidget.MeasureContext

// Menu is [gamewidget.Menu].
type Menu = gamewidget.Menu

// MenuButton is [gamewidget.MenuButton].
type MenuButton = gamewidget.MenuButton

// MenuCheck is [gamewidget.MenuCheck].
type MenuCheck = gamewidget.MenuCheck

// MenuItem is [gamewidget.MenuItem].
type MenuItem = gamewidget.MenuItem

// MenuOptions is [gamewidget.MenuOptions].
type MenuOptions = gamewidget.MenuOptions

// MenuPlacement is [gamewidget.MenuPlacement].
type MenuPlacement = gamewidget.MenuPlacement

// MenuPositionMode is [gamewidget.MenuPositionMode].
type MenuPositionMode = gamewidget.MenuPositionMode

// NavAction is [gamewidget.NavAction].
type NavAction = gamewidget.NavAction

// NavHandler is [gamewidget.NavHandler].
type NavHandler = gamewidget.NavHandler

// NavOverrides is [gamewidget.NavOverrides].
type NavOverrides = gamewidget.NavOverrides

// NineSlice is [gamewidget.NineSlice].
type NineSlice = gamewidget.NineSlice

// NineSliceInsets is [gamewidget.NineSliceInsets].
type NineSliceInsets = gamewidget.NineSliceInsets

// OSKAction is [gamewidget.OSKAction].
type OSKAction = gamewidget.OSKAction

// OSKLayout is [gamewidget.OSKLayout].
type OSKLayout = gamewidget.OSKLayout

// OnScreenKeyboard is [gamewidget.OnScreenKeyboard].
type OnScreenKeyboard = gamewidget.OnScreenKeyboard

// Panel is [gamewidget.Panel].
type Panel = gamewidget.Panel

// ParentalChallenge is [gamewidget.ParentalChallenge].
type ParentalChallenge = gamewidget.ParentalChallenge

// ParentalGate is [gamewidget.ParentalGate].
type ParentalGate = gamewidget.ParentalGate

// ParentalGateConfig is [gamewidget.ParentalGateConfig].
type ParentalGateConfig = gamewidget.ParentalGateConfig

// ParentalGateText is [gamewidget.ParentalGateText].
type ParentalGateText = gamewidget.ParentalGateText

// PartStyle is [gamewidget.PartStyle].
type PartStyle = gamewidget.PartStyle

// Pivot is [gamewidget.Pivot].
type Pivot = gamewidget.Pivot

// PointerEvent is [gamewidget.PointerEvent].
type PointerEvent = gamewidget.PointerEvent

// PointerFilter is [gamewidget.PointerFilter].
type PointerFilter = gamewidget.PointerFilter

// PointerHandler is [gamewidget.PointerHandler].
type PointerHandler = gamewidget.PointerHandler

// PointerKind is [gamewidget.PointerKind].
type PointerKind = gamewidget.PointerKind

// PointerResult is [gamewidget.PointerResult].
type PointerResult = gamewidget.PointerResult

// ProgressBar is [gamewidget.ProgressBar].
type ProgressBar = gamewidget.ProgressBar

// RichLabel is [gamewidget.RichLabel].
type RichLabel = gamewidget.RichLabel

// Root is [gamewidget.Root].
type Root = gamewidget.Root

// ScaleMode is [gamewidget.ScaleMode].
type ScaleMode = gamewidget.ScaleMode

// ScanOptions is [gamewidget.ScanOptions].
type ScanOptions = gamewidget.ScanOptions

// ScreenAnchor is [gamewidget.ScreenAnchor].
type ScreenAnchor = gamewidget.ScreenAnchor

// ScreenBackdropDoc is [gamewidget.ScreenBackdropDoc].
type ScreenBackdropDoc = gamewidget.ScreenBackdropDoc

// ScreenCamera3DDoc is [gamewidget.ScreenCamera3DDoc].
type ScreenCamera3DDoc = gamewidget.ScreenCamera3DDoc

// ScreenBuildOptions is [gamewidget.ScreenBuildOptions].
type ScreenBuildOptions = gamewidget.ScreenBuildOptions

// ScreenCanvas is [gamewidget.ScreenCanvas].
type ScreenCanvas = gamewidget.ScreenCanvas

// ScreenCheckOptions is [gamewidget.ScreenCheckOptions].
type ScreenCheckOptions = gamewidget.ScreenCheckOptions

// ScreenClip is [gamewidget.ScreenClip].
type ScreenClip = gamewidget.ScreenClip

// ScreenDoc is [gamewidget.ScreenDoc].
type ScreenDoc = gamewidget.ScreenDoc

// ScreenIssue is [gamewidget.ScreenIssue].
type ScreenIssue = gamewidget.ScreenIssue

// ScreenIssueCode is [gamewidget.ScreenIssueCode].
type ScreenIssueCode = gamewidget.ScreenIssueCode

// ScreenIssueSeverity is [gamewidget.ScreenIssueSeverity].
type ScreenIssueSeverity = gamewidget.ScreenIssueSeverity

// ScreenMaterialDoc is [gamewidget.ScreenMaterialDoc].
type ScreenMaterialDoc = gamewidget.ScreenMaterialDoc

// ScreenMaterialMode is [gamewidget.ScreenMaterialMode].
type ScreenMaterialMode = gamewidget.ScreenMaterialMode

// ScreenNodeDoc is [gamewidget.ScreenNodeDoc].
type ScreenNodeDoc = gamewidget.ScreenNodeDoc

// ScreenNodeOverride is [gamewidget.ScreenNodeOverride].
type ScreenNodeOverride = gamewidget.ScreenNodeOverride

// ScreenNodeOverrideDoc is [gamewidget.ScreenNodeOverrideDoc].
type ScreenNodeOverrideDoc = gamewidget.ScreenNodeOverrideDoc

// ScreenNodeType is [gamewidget.ScreenNodeType].
type ScreenNodeType = gamewidget.ScreenNodeType

// ScreenOffsetDoc is [gamewidget.ScreenOffsetDoc].
type ScreenOffsetDoc = gamewidget.ScreenOffsetDoc

// ScreenOrientation is [gamewidget.ScreenOrientation].
type ScreenOrientation = gamewidget.ScreenOrientation

// ScreenPaddingDoc is [gamewidget.ScreenPaddingDoc].
type ScreenPaddingDoc = gamewidget.ScreenPaddingDoc

// ScreenReconnectOptions is [gamewidget.ScreenReconnectOptions].
type ScreenReconnectOptions = gamewidget.ScreenReconnectOptions

// ScreenScaleMode is [gamewidget.ScreenScaleMode].
type ScreenScaleMode = gamewidget.ScreenScaleMode

// ScreenStateSetDoc is [gamewidget.ScreenStateSetDoc].
type ScreenStateSetDoc = gamewidget.ScreenStateSetDoc

// ScreenStateSetInfo is [gamewidget.ScreenStateSetInfo].
type ScreenStateSetInfo = gamewidget.ScreenStateSetInfo

// ScreenTabDoc is [gamewidget.ScreenTabDoc].
type ScreenTabDoc = gamewidget.ScreenTabDoc

// Scroll is [gamewidget.Scroll].
type Scroll = gamewidget.Scroll

// ScrollAlign is [gamewidget.ScrollAlign].
type ScrollAlign = gamewidget.ScrollAlign

// ScrollDirection is [gamewidget.ScrollDirection].
type ScrollDirection = gamewidget.ScrollDirection

// ScrollList is [gamewidget.ScrollList].
type ScrollList = gamewidget.ScrollList

// ScrollbarVisibility is [gamewidget.ScrollbarVisibility].
type ScrollbarVisibility = gamewidget.ScrollbarVisibility

// SettingsAction is [gamewidget.SettingsAction].
type SettingsAction = gamewidget.SettingsAction

// SettingsAudioBus is [gamewidget.SettingsAudioBus].
type SettingsAudioBus = gamewidget.SettingsAudioBus

// SettingsConflictPolicy is [gamewidget.SettingsConflictPolicy].
type SettingsConflictPolicy = gamewidget.SettingsConflictPolicy

// SettingsLocale is [gamewidget.SettingsLocale].
type SettingsLocale = gamewidget.SettingsLocale

// SettingsMenu is [gamewidget.SettingsMenu].
type SettingsMenu = gamewidget.SettingsMenu

// SettingsMenuConfig is [gamewidget.SettingsMenuConfig].
type SettingsMenuConfig = gamewidget.SettingsMenuConfig

// SettingsOptionItem is [gamewidget.SettingsOptionItem].
type SettingsOptionItem = gamewidget.SettingsOptionItem

// SettingsResolution is [gamewidget.SettingsResolution].
type SettingsResolution = gamewidget.SettingsResolution

// SettingsTab is [gamewidget.SettingsTab].
type SettingsTab = gamewidget.SettingsTab

// SettingsText is [gamewidget.SettingsText].
type SettingsText = gamewidget.SettingsText

// SizeMode is [gamewidget.SizeMode].
type SizeMode = gamewidget.SizeMode

// Slider is [gamewidget.Slider].
type Slider = gamewidget.Slider

// Spacer is [gamewidget.Spacer].
type Spacer = gamewidget.Spacer

// SpatialNavigator is [gamewidget.SpatialNavigator].
type SpatialNavigator = gamewidget.SpatialNavigator

// SpinBox is [gamewidget.SpinBox].
type SpinBox = gamewidget.SpinBox

// SplitContainer is [gamewidget.SplitContainer].
type SplitContainer = gamewidget.SplitContainer

// SplitOrientation is [gamewidget.SplitOrientation].
type SplitOrientation = gamewidget.SplitOrientation

// SpriteRow is [gamewidget.SpriteRow].
type SpriteRow = gamewidget.SpriteRow

// StateStyle is [gamewidget.StateStyle].
type StateStyle = gamewidget.StateStyle

// StyleBox is [gamewidget.StyleBox].
type StyleBox = gamewidget.StyleBox

// SubViewport3D is [gamewidget.SubViewport3D].
type SubViewport3D = gamewidget.SubViewport3D

// SubViewport3DCameraPreset is [gamewidget.SubViewport3DCameraPreset].
type SubViewport3DCameraPreset = gamewidget.SubViewport3DCameraPreset

// SubViewport3DGPURenderer is [gamewidget.SubViewport3DGPURenderer].
type SubViewport3DGPURenderer = gamewidget.SubViewport3DGPURenderer

// SubViewport3DInteraction is [gamewidget.SubViewport3DInteraction].
type SubViewport3DInteraction = gamewidget.SubViewport3DInteraction

// SubViewport3DMode is [gamewidget.SubViewport3DMode].
type SubViewport3DMode = gamewidget.SubViewport3DMode

// SubViewport3DOrbit is [gamewidget.SubViewport3DOrbit].
type SubViewport3DOrbit = gamewidget.SubViewport3DOrbit

// SubViewport3DOverlay is [gamewidget.SubViewport3DOverlay].
type SubViewport3DOverlay = gamewidget.SubViewport3DOverlay

// SubViewport3DRegion is [gamewidget.SubViewport3DRegion].
type SubViewport3DRegion = gamewidget.SubViewport3DRegion

// SubViewport3DRenderConfig is [gamewidget.SubViewport3DRenderConfig].
type SubViewport3DRenderConfig = gamewidget.SubViewport3DRenderConfig

// SubViewport3DRenderer is [gamewidget.SubViewport3DRenderer].
type SubViewport3DRenderer = gamewidget.SubViewport3DRenderer

// SubViewport3DSampleLimiter is [gamewidget.SubViewport3DSampleLimiter].
type SubViewport3DSampleLimiter = gamewidget.SubViewport3DSampleLimiter

// SubViewport3DUpdateMode is [gamewidget.SubViewport3DUpdateMode].
type SubViewport3DUpdateMode = gamewidget.SubViewport3DUpdateMode

// StyleBoxKind is [gamewidget.StyleBoxKind].
type StyleBoxKind = gamewidget.StyleBoxKind

// SystemKeyboard is [gamewidget.SystemKeyboard].
type SystemKeyboard = gamewidget.SystemKeyboard

// SystemKeyboardRequest is [gamewidget.SystemKeyboardRequest].
type SystemKeyboardRequest = gamewidget.SystemKeyboardRequest

// Tab is [gamewidget.Tab].
type Tab = gamewidget.Tab

// Tabs is [gamewidget.Tabs].
type Tabs = gamewidget.Tabs

// TextArea is [gamewidget.TextArea].
type TextArea = gamewidget.TextArea

// TextDrawParams is [gamewidget.TextDrawParams].
type TextDrawParams = gamewidget.TextDrawParams

// TextDrawer is [gamewidget.TextDrawer].
type TextDrawer = gamewidget.TextDrawer

// TextField is [gamewidget.TextField].
type TextField = gamewidget.TextField

// TextFilter is [gamewidget.TextFilter].
type TextFilter = gamewidget.TextFilter

// TextInputOptions is [gamewidget.TextInputOptions].
type TextInputOptions = gamewidget.TextInputOptions

// TextMeasurer is [gamewidget.TextMeasurer].
type TextMeasurer = gamewidget.TextMeasurer

// Theme is [gamewidget.Theme].
type Theme = gamewidget.Theme

// Toggle is [gamewidget.Toggle].
type Toggle = gamewidget.Toggle

// ToggleStyle is [gamewidget.ToggleStyle].
type ToggleStyle = gamewidget.ToggleStyle

// Tooltip is [gamewidget.Tooltip].
type Tooltip = gamewidget.Tooltip

// TooltipPlacement is [gamewidget.TooltipPlacement].
type TooltipPlacement = gamewidget.TooltipPlacement

// TooltipPlacementResult is [gamewidget.TooltipPlacementResult].
type TooltipPlacementResult = gamewidget.TooltipPlacementResult

// TooltipState is [gamewidget.TooltipState].
type TooltipState = gamewidget.TooltipState

// TouchButton is [gamewidget.TouchButton].
type TouchButton = gamewidget.TouchButton

// TouchStick is [gamewidget.TouchStick].
type TouchStick = gamewidget.TouchStick

// Transform is [gamewidget.Transform].
type Transform = gamewidget.Transform

// Tree is [gamewidget.Tree].
type Tree = gamewidget.Tree

// TreeItem is [gamewidget.TreeItem].
type TreeItem = gamewidget.TreeItem

// UIMaterial is [gamewidget.UIMaterial].
type UIMaterial = gamewidget.UIMaterial

// UIMaterialMode is [gamewidget.UIMaterialMode].
type UIMaterialMode = gamewidget.UIMaterialMode

// UIMaterialPreset is [gamewidget.UIMaterialPreset].
type UIMaterialPreset = gamewidget.UIMaterialPreset

// VBox is [gamewidget.VBox].
type VBox = gamewidget.VBox

// Viewport is [gamewidget.Viewport].
type Viewport = gamewidget.Viewport

// VirtualViewport is [gamewidget.VirtualViewport].
type VirtualViewport = gamewidget.VirtualViewport

// Widget is [gamewidget.Widget].
type Widget = gamewidget.Widget

// WidgetState is [gamewidget.WidgetState].
type WidgetState = gamewidget.WidgetState

// WidgetStyle is [gamewidget.WidgetStyle].
type WidgetStyle = gamewidget.WidgetStyle

// WorldAnchor is [gamewidget.WorldAnchor].
type WorldAnchor = gamewidget.WorldAnchor

// WorldProjection is [gamewidget.WorldProjection].
type WorldProjection = gamewidget.WorldProjection

// AccessibleButton is [gamewidget.AccessibleButton].
const AccessibleButton = gamewidget.AccessibleButton

// AccessibleCheckbox is [gamewidget.AccessibleCheckbox].
const AccessibleCheckbox = gamewidget.AccessibleCheckbox

// AccessibleGroup is [gamewidget.AccessibleGroup].
const AccessibleGroup = gamewidget.AccessibleGroup

// AccessibleLabel is [gamewidget.AccessibleLabel].
const AccessibleLabel = gamewidget.AccessibleLabel

// AccessibleListItem is [gamewidget.AccessibleListItem].
const AccessibleListItem = gamewidget.AccessibleListItem

// AccessibleSlider is [gamewidget.AccessibleSlider].
const AccessibleSlider = gamewidget.AccessibleSlider

// AgeGateKey13To15 is [gamewidget.AgeGateKey13To15].
const AgeGateKey13To15 = gamewidget.AgeGateKey13To15

// AgeGateKey16To17 is [gamewidget.AgeGateKey16To17].
const AgeGateKey16To17 = gamewidget.AgeGateKey16To17

// AgeGateKeyAdult is [gamewidget.AgeGateKeyAdult].
const AgeGateKeyAdult = gamewidget.AgeGateKeyAdult

// AgeGateKeyBirthDateTitle is [gamewidget.AgeGateKeyBirthDateTitle].
const AgeGateKeyBirthDateTitle = gamewidget.AgeGateKeyBirthDateTitle

// AgeGateKeyBody is [gamewidget.AgeGateKeyBody].
const AgeGateKeyBody = gamewidget.AgeGateKeyBody

// AgeGateKeyConfirm is [gamewidget.AgeGateKeyConfirm].
const AgeGateKeyConfirm = gamewidget.AgeGateKeyConfirm

// AgeGateKeyDay is [gamewidget.AgeGateKeyDay].
const AgeGateKeyDay = gamewidget.AgeGateKeyDay

// AgeGateKeyInvalidDate is [gamewidget.AgeGateKeyInvalidDate].
const AgeGateKeyInvalidDate = gamewidget.AgeGateKeyInvalidDate

// AgeGateKeyMonth is [gamewidget.AgeGateKeyMonth].
const AgeGateKeyMonth = gamewidget.AgeGateKeyMonth

// AgeGateKeySaveError is [gamewidget.AgeGateKeySaveError].
const AgeGateKeySaveError = gamewidget.AgeGateKeySaveError

// AgeGateKeySelectPrompt is [gamewidget.AgeGateKeySelectPrompt].
const AgeGateKeySelectPrompt = gamewidget.AgeGateKeySelectPrompt

// AgeGateKeyTitle is [gamewidget.AgeGateKeyTitle].
const AgeGateKeyTitle = gamewidget.AgeGateKeyTitle

// AgeGateKeyUnder13 is [gamewidget.AgeGateKeyUnder13].
const AgeGateKeyUnder13 = gamewidget.AgeGateKeyUnder13

// AgeGateKeyYear is [gamewidget.AgeGateKeyYear].
const AgeGateKeyYear = gamewidget.AgeGateKeyYear

// AgeGateModeBands is [gamewidget.AgeGateModeBands].
const AgeGateModeBands = gamewidget.AgeGateModeBands

// AgeGateModeBirthDate is [gamewidget.AgeGateModeBirthDate].
const AgeGateModeBirthDate = gamewidget.AgeGateModeBirthDate

// AlignCenter is [gamewidget.AlignCenter].
const AlignCenter = gamewidget.AlignCenter

// AlignDefault is [gamewidget.AlignDefault].
const AlignDefault = gamewidget.AlignDefault

// AlignEnd is [gamewidget.AlignEnd].
const AlignEnd = gamewidget.AlignEnd

// AlignStart is [gamewidget.AlignStart].
const AlignStart = gamewidget.AlignStart

// AlignStretch is [gamewidget.AlignStretch].
const AlignStretch = gamewidget.AlignStretch

// AnchorBottomCenter is [gamewidget.AnchorBottomCenter].
const AnchorBottomCenter = gamewidget.AnchorBottomCenter

// AnchorBottomLeft is [gamewidget.AnchorBottomLeft].
const AnchorBottomLeft = gamewidget.AnchorBottomLeft

// AnchorBottomRight is [gamewidget.AnchorBottomRight].
const AnchorBottomRight = gamewidget.AnchorBottomRight

// AnchorCenter is [gamewidget.AnchorCenter].
const AnchorCenter = gamewidget.AnchorCenter

// AnchorCenterLeft is [gamewidget.AnchorCenterLeft].
const AnchorCenterLeft = gamewidget.AnchorCenterLeft

// AnchorCenterRight is [gamewidget.AnchorCenterRight].
const AnchorCenterRight = gamewidget.AnchorCenterRight

// AnchorFill is [gamewidget.AnchorFill].
const AnchorFill = gamewidget.AnchorFill

// AnchorTopCenter is [gamewidget.AnchorTopCenter].
const AnchorTopCenter = gamewidget.AnchorTopCenter

// AnchorTopLeft is [gamewidget.AnchorTopLeft].
const AnchorTopLeft = gamewidget.AnchorTopLeft

// AnchorTopRight is [gamewidget.AnchorTopRight].
const AnchorTopRight = gamewidget.AnchorTopRight

// AspectCover is [gamewidget.AspectCover].
const AspectCover = gamewidget.AspectCover

// AspectFit is [gamewidget.AspectFit].
const AspectFit = gamewidget.AspectFit

// AspectHeightControlsWidth is [gamewidget.AspectHeightControlsWidth].
const AspectHeightControlsWidth = gamewidget.AspectHeightControlsWidth

// AspectWidthControlsHeight is [gamewidget.AspectWidthControlsHeight].
const AspectWidthControlsHeight = gamewidget.AspectWidthControlsHeight

// CADPAAge12Plus is [gamewidget.CADPAAge12Plus].
const CADPAAge12Plus = gamewidget.CADPAAge12Plus

// CADPAAge16Plus is [gamewidget.CADPAAge16Plus].
const CADPAAge16Plus = gamewidget.CADPAAge16Plus

// CADPAAge18Plus is [gamewidget.CADPAAge18Plus].
const CADPAAge18Plus = gamewidget.CADPAAge18Plus

// CADPAAge8Plus is [gamewidget.CADPAAge8Plus].
const CADPAAge8Plus = gamewidget.CADPAAge8Plus

// CheckBox is [gamewidget.CheckBox].
const CheckBox = gamewidget.CheckBox

// CheckNone is [gamewidget.CheckNone].
const CheckNone = gamewidget.CheckNone

// CheckRadio is [gamewidget.CheckRadio].
const CheckRadio = gamewidget.CheckRadio

// ChinaHealthAdvisoryText is [gamewidget.ChinaHealthAdvisoryText].
const ChinaHealthAdvisoryText = gamewidget.ChinaHealthAdvisoryText

// ChinaHealthAdvisoryTitle is [gamewidget.ChinaHealthAdvisoryTitle].
const ChinaHealthAdvisoryTitle = gamewidget.ChinaHealthAdvisoryTitle

// ColorPartAlpha is [gamewidget.ColorPartAlpha].
const ColorPartAlpha = gamewidget.ColorPartAlpha

// ColorPartHex is [gamewidget.ColorPartHex].
const ColorPartHex = gamewidget.ColorPartHex

// ColorPartHue is [gamewidget.ColorPartHue].
const ColorPartHue = gamewidget.ColorPartHue

// ColorPartPresets is [gamewidget.ColorPartPresets].
const ColorPartPresets = gamewidget.ColorPartPresets

// ColorPartSV is [gamewidget.ColorPartSV].
const ColorPartSV = gamewidget.ColorPartSV

// ConflictClear is [gamewidget.ConflictClear].
const ConflictClear = gamewidget.ConflictClear

// ConflictRefuse is [gamewidget.ConflictRefuse].
const ConflictRefuse = gamewidget.ConflictRefuse

// ConflictSwap is [gamewidget.ConflictSwap].
const ConflictSwap = gamewidget.ConflictSwap

// ConsentKeyAcceptAll is [gamewidget.ConsentKeyAcceptAll].
const ConsentKeyAcceptAll = gamewidget.ConsentKeyAcceptAll

// ConsentKeyBody is [gamewidget.ConsentKeyBody].
const ConsentKeyBody = gamewidget.ConsentKeyBody

// ConsentKeyGPCNotice is [gamewidget.ConsentKeyGPCNotice].
const ConsentKeyGPCNotice = gamewidget.ConsentKeyGPCNotice

// ConsentKeyNotSet is [gamewidget.ConsentKeyNotSet].
const ConsentKeyNotSet = gamewidget.ConsentKeyNotSet

// ConsentKeyPolicy is [gamewidget.ConsentKeyPolicy].
const ConsentKeyPolicy = gamewidget.ConsentKeyPolicy

// ConsentKeyRecorded is [gamewidget.ConsentKeyRecorded].
const ConsentKeyRecorded = gamewidget.ConsentKeyRecorded

// ConsentKeyRejectAll is [gamewidget.ConsentKeyRejectAll].
const ConsentKeyRejectAll = gamewidget.ConsentKeyRejectAll

// ConsentKeySave is [gamewidget.ConsentKeySave].
const ConsentKeySave = gamewidget.ConsentKeySave

// ConsentKeySaveError is [gamewidget.ConsentKeySaveError].
const ConsentKeySaveError = gamewidget.ConsentKeySaveError

// ConsentKeySettingsTitle is [gamewidget.ConsentKeySettingsTitle].
const ConsentKeySettingsTitle = gamewidget.ConsentKeySettingsTitle

// ConsentKeyStateAllowed is [gamewidget.ConsentKeyStateAllowed].
const ConsentKeyStateAllowed = gamewidget.ConsentKeyStateAllowed

// ConsentKeyStateDenied is [gamewidget.ConsentKeyStateDenied].
const ConsentKeyStateDenied = gamewidget.ConsentKeyStateDenied

// ConsentKeyTitle is [gamewidget.ConsentKeyTitle].
const ConsentKeyTitle = gamewidget.ConsentKeyTitle

// CreditsFileVersion is [gamewidget.CreditsFileVersion].
const CreditsFileVersion = gamewidget.CreditsFileVersion

// CreditsOverlayAbout is [gamewidget.CreditsOverlayAbout].
const CreditsOverlayAbout = gamewidget.CreditsOverlayAbout

// CreditsOverlayCredits is [gamewidget.CreditsOverlayCredits].
const CreditsOverlayCredits = gamewidget.CreditsOverlayCredits

// CreditsOverlayNone is [gamewidget.CreditsOverlayNone].
const CreditsOverlayNone = gamewidget.CreditsOverlayNone

// CreditsSchemaComment is [gamewidget.CreditsSchemaComment].
const CreditsSchemaComment = gamewidget.CreditsSchemaComment

// CreditsSchemaURL is [gamewidget.CreditsSchemaURL].
const CreditsSchemaURL = gamewidget.CreditsSchemaURL

// DefaultDragReturnDuration is [gamewidget.DefaultDragReturnDuration].
const DefaultDragReturnDuration = gamewidget.DefaultDragReturnDuration

// DefaultDragSlop is [gamewidget.DefaultDragSlop].
const DefaultDragSlop = gamewidget.DefaultDragSlop

// DefaultLongPressDuration is [gamewidget.DefaultLongPressDuration].
const DefaultLongPressDuration = gamewidget.DefaultLongPressDuration

// DefaultLongPressMoveSlop is [gamewidget.DefaultLongPressMoveSlop].
const DefaultLongPressMoveSlop = gamewidget.DefaultLongPressMoveSlop

// DefaultParentalGateMaxAttempts is [gamewidget.DefaultParentalGateMaxAttempts].
const DefaultParentalGateMaxAttempts = gamewidget.DefaultParentalGateMaxAttempts

// DefaultPlaceholderSample is [gamewidget.DefaultPlaceholderSample].
const DefaultPlaceholderSample = gamewidget.DefaultPlaceholderSample

// DefaultScreenFontSize is [gamewidget.DefaultScreenFontSize].
const DefaultScreenFontSize = gamewidget.DefaultScreenFontSize

// DefaultTooltipDelay is [gamewidget.DefaultTooltipDelay].
const DefaultTooltipDelay = gamewidget.DefaultTooltipDelay

// DefaultTooltipGap is [gamewidget.DefaultTooltipGap].
const DefaultTooltipGap = gamewidget.DefaultTooltipGap

// DefaultTooltipOffsetX is [gamewidget.DefaultTooltipOffsetX].
const DefaultTooltipOffsetX = gamewidget.DefaultTooltipOffsetX

// DefaultTooltipOffsetY is [gamewidget.DefaultTooltipOffsetY].
const DefaultTooltipOffsetY = gamewidget.DefaultTooltipOffsetY

// DeviceDesktop is [gamewidget.DeviceDesktop].
const DeviceDesktop = gamewidget.DeviceDesktop

// DevicePhone is [gamewidget.DevicePhone].
const DevicePhone = gamewidget.DevicePhone

// DeviceTablet is [gamewidget.DeviceTablet].
const DeviceTablet = gamewidget.DeviceTablet

// DeviceUltrawide is [gamewidget.DeviceUltrawide].
const DeviceUltrawide = gamewidget.DeviceUltrawide

// FillBottomToTop is [gamewidget.FillBottomToTop].
const FillBottomToTop = gamewidget.FillBottomToTop

// FillCenterHorizontal is [gamewidget.FillCenterHorizontal].
const FillCenterHorizontal = gamewidget.FillCenterHorizontal

// FillCenterVertical is [gamewidget.FillCenterVertical].
const FillCenterVertical = gamewidget.FillCenterVertical

// FillClockwise is [gamewidget.FillClockwise].
const FillClockwise = gamewidget.FillClockwise

// FillCounterClockwise is [gamewidget.FillCounterClockwise].
const FillCounterClockwise = gamewidget.FillCounterClockwise

// FillLeftToRight is [gamewidget.FillLeftToRight].
const FillLeftToRight = gamewidget.FillLeftToRight

// FillRightToLeft is [gamewidget.FillRightToLeft].
const FillRightToLeft = gamewidget.FillRightToLeft

// FillTopToBottom is [gamewidget.FillTopToBottom].
const FillTopToBottom = gamewidget.FillTopToBottom

// FirstLaunchSettingsKey is [gamewidget.FirstLaunchSettingsKey].
const FirstLaunchSettingsKey = gamewidget.FirstLaunchSettingsKey

// Horizontal is [gamewidget.Horizontal].
const Horizontal = gamewidget.Horizontal

// ImageScaleKeepAspect is [gamewidget.ImageScaleKeepAspect].
const ImageScaleKeepAspect = gamewidget.ImageScaleKeepAspect

// ImageScaleKeepAspectCentered is [gamewidget.ImageScaleKeepAspectCentered].
const ImageScaleKeepAspectCentered = gamewidget.ImageScaleKeepAspectCentered

// ImageScaleKeepAspectCovered is [gamewidget.ImageScaleKeepAspectCovered].
const ImageScaleKeepAspectCovered = gamewidget.ImageScaleKeepAspectCovered

// ImageScaleNineSlice is [gamewidget.ImageScaleNineSlice].
const ImageScaleNineSlice = gamewidget.ImageScaleNineSlice

// ImageScaleSimple is [gamewidget.ImageScaleSimple].
const ImageScaleSimple = gamewidget.ImageScaleSimple

// ImageScaleTile is [gamewidget.ImageScaleTile].
const ImageScaleTile = gamewidget.ImageScaleTile

// IntegerScale is [gamewidget.IntegerScale].
const IntegerScale = gamewidget.IntegerScale

// IssueLowContrast is [gamewidget.IssueLowContrast].
const IssueLowContrast = gamewidget.IssueLowContrast

// IssueMissingTextKey is [gamewidget.IssueMissingTextKey].
const IssueMissingTextKey = gamewidget.IssueMissingTextKey

// IssueOutsideSafeArea is [gamewidget.IssueOutsideSafeArea].
const IssueOutsideSafeArea = gamewidget.IssueOutsideSafeArea

// IssueTextOverflow is [gamewidget.IssueTextOverflow].
const IssueTextOverflow = gamewidget.IssueTextOverflow

// IssueTextOverrun is [gamewidget.IssueTextOverrun].
const IssueTextOverrun = gamewidget.IssueTextOverrun

// IssueTitleBarOverlap is [gamewidget.IssueTitleBarOverlap].
const IssueTitleBarOverlap = gamewidget.IssueTitleBarOverlap

// IssueTouchAreaTooSmall is [gamewidget.IssueTouchAreaTooSmall].
const IssueTouchAreaTooSmall = gamewidget.IssueTouchAreaTooSmall

// IssueUnknownCustomKind is [gamewidget.IssueUnknownCustomKind].
const IssueUnknownCustomKind = gamewidget.IssueUnknownCustomKind

// IssueUnknownVariation is [gamewidget.IssueUnknownVariation].
const IssueUnknownVariation = gamewidget.IssueUnknownVariation

// JustifyCenter is [gamewidget.JustifyCenter].
const JustifyCenter = gamewidget.JustifyCenter

// JustifyEnd is [gamewidget.JustifyEnd].
const JustifyEnd = gamewidget.JustifyEnd

// JustifySpaceBetween is [gamewidget.JustifySpaceBetween].
const JustifySpaceBetween = gamewidget.JustifySpaceBetween

// JustifyStart is [gamewidget.JustifyStart].
const JustifyStart = gamewidget.JustifyStart

// KeyboardASCII is [gamewidget.KeyboardASCII].
const KeyboardASCII = gamewidget.KeyboardASCII

// KeyboardEmail is [gamewidget.KeyboardEmail].
const KeyboardEmail = gamewidget.KeyboardEmail

// KeyboardNumber is [gamewidget.KeyboardNumber].
const KeyboardNumber = gamewidget.KeyboardNumber

// KeyboardText is [gamewidget.KeyboardText].
const KeyboardText = gamewidget.KeyboardText

// KeyboardURL is [gamewidget.KeyboardURL].
const KeyboardURL = gamewidget.KeyboardURL

// LevelCurrent is [gamewidget.LevelCurrent].
const LevelCurrent = gamewidget.LevelCurrent

// LevelDone is [gamewidget.LevelDone].
const LevelDone = gamewidget.LevelDone

// LevelLocked is [gamewidget.LevelLocked].
const LevelLocked = gamewidget.LevelLocked

// MaxResolvedScreenNodes is [gamewidget.MaxResolvedScreenNodes].
const MaxResolvedScreenNodes = gamewidget.MaxResolvedScreenNodes

// MaxScreenNesting is [gamewidget.MaxScreenNesting].
const MaxScreenNesting = gamewidget.MaxScreenNesting

// MaxTextScale is [gamewidget.MaxTextScale].
const MaxTextScale = gamewidget.MaxTextScale

// MenuAnchorPosition is [gamewidget.MenuAnchorPosition].
const MenuAnchorPosition = gamewidget.MenuAnchorPosition

// MenuSheetPosition is [gamewidget.MenuSheetPosition].
const MenuSheetPosition = gamewidget.MenuSheetPosition

// MinTextContrastRatio is [gamewidget.MinTextContrastRatio].
const MinTextContrastRatio = gamewidget.MinTextContrastRatio

// MinTextScale is [gamewidget.MinTextScale].
const MinTextScale = gamewidget.MinTextScale

// MinTouchTargetSize is [gamewidget.MinTouchTargetSize].
const MinTouchTargetSize = gamewidget.MinTouchTargetSize

// NavBack is [gamewidget.NavBack].
const NavBack = gamewidget.NavBack

// NavConfirm is [gamewidget.NavConfirm].
const NavConfirm = gamewidget.NavConfirm

// NavDown is [gamewidget.NavDown].
const NavDown = gamewidget.NavDown

// NavLeft is [gamewidget.NavLeft].
const NavLeft = gamewidget.NavLeft

// NavNextTab is [gamewidget.NavNextTab].
const NavNextTab = gamewidget.NavNextTab

// NavNone is [gamewidget.NavNone].
const NavNone = gamewidget.NavNone

// NavPrevTab is [gamewidget.NavPrevTab].
const NavPrevTab = gamewidget.NavPrevTab

// NavRight is [gamewidget.NavRight].
const NavRight = gamewidget.NavRight

// NavUp is [gamewidget.NavUp].
const NavUp = gamewidget.NavUp

// NodeActionBar is [gamewidget.NodeActionBar].
const NodeActionBar = gamewidget.NodeActionBar

// NodeAspectBox is [gamewidget.NodeAspectBox].
const NodeAspectBox = gamewidget.NodeAspectBox

// NodeButton is [gamewidget.NodeButton].
const NodeButton = gamewidget.NodeButton

// NodeColorButton is [gamewidget.NodeColorButton].
const NodeColorButton = gamewidget.NodeColorButton

// NodeColorRect is [gamewidget.NodeColorRect].
const NodeColorRect = gamewidget.NodeColorRect

// NodeContainer is [gamewidget.NodeContainer].
const NodeContainer = gamewidget.NodeContainer

// NodeControllerReconnect is [gamewidget.NodeControllerReconnect].
const NodeControllerReconnect = gamewidget.NodeControllerReconnect

// NodeCustom is [gamewidget.NodeCustom].
const NodeCustom = gamewidget.NodeCustom

// NodeViewport3D is [gamewidget.NodeViewport3D].
const NodeViewport3D = gamewidget.NodeViewport3D

// NodeFlow is [gamewidget.NodeFlow].
const NodeFlow = gamewidget.NodeFlow

// NodeGrid is [gamewidget.NodeGrid].
const NodeGrid = gamewidget.NodeGrid

// NodeHBox is [gamewidget.NodeHBox].
const NodeHBox = gamewidget.NodeHBox

// NodeImage is [gamewidget.NodeImage].
const NodeImage = gamewidget.NodeImage

// NodeImageProgress is [gamewidget.NodeImageProgress].
const NodeImageProgress = gamewidget.NodeImageProgress

// NodeLabel is [gamewidget.NodeLabel].
const NodeLabel = gamewidget.NodeLabel

// NodeList is [gamewidget.NodeList].
const NodeList = gamewidget.NodeList

// NodeProgressBar is [gamewidget.NodeProgressBar].
const NodeProgressBar = gamewidget.NodeProgressBar

// NodePrompt is [gamewidget.NodePrompt].
const NodePrompt = gamewidget.NodePrompt

// NodeRichLabel is [gamewidget.NodeRichLabel].
const NodeRichLabel = gamewidget.NodeRichLabel

// NodeScroll is [gamewidget.NodeScroll].
const NodeScroll = gamewidget.NodeScroll

// NodeSlider is [gamewidget.NodeSlider].
const NodeSlider = gamewidget.NodeSlider

// NodeSpinBox is [gamewidget.NodeSpinBox].
const NodeSpinBox = gamewidget.NodeSpinBox

// NodeSplitContainer is [gamewidget.NodeSplitContainer].
const NodeSplitContainer = gamewidget.NodeSplitContainer

// NodeSpriteRow is [gamewidget.NodeSpriteRow].
const NodeSpriteRow = gamewidget.NodeSpriteRow

// NodeTabs is [gamewidget.NodeTabs].
const NodeTabs = gamewidget.NodeTabs

// NodeTextField is [gamewidget.NodeTextField].
const NodeTextField = gamewidget.NodeTextField

// NodeToggle is [gamewidget.NodeToggle].
const NodeToggle = gamewidget.NodeToggle

// NodeTouchButton is [gamewidget.NodeTouchButton].
const NodeTouchButton = gamewidget.NodeTouchButton

// NodeTouchStick is [gamewidget.NodeTouchStick].
const NodeTouchStick = gamewidget.NodeTouchStick

// NodeVBox is [gamewidget.NodeVBox].
const NodeVBox = gamewidget.NodeVBox

// OSKActionBackspace is [gamewidget.OSKActionBackspace].
const OSKActionBackspace = gamewidget.OSKActionBackspace

// OSKActionCancel is [gamewidget.OSKActionCancel].
const OSKActionCancel = gamewidget.OSKActionCancel

// OSKActionDone is [gamewidget.OSKActionDone].
const OSKActionDone = gamewidget.OSKActionDone

// OSKActionNone is [gamewidget.OSKActionNone].
const OSKActionNone = gamewidget.OSKActionNone

// OSKActionShift is [gamewidget.OSKActionShift].
const OSKActionShift = gamewidget.OSKActionShift

// OSKActionSpace is [gamewidget.OSKActionSpace].
const OSKActionSpace = gamewidget.OSKActionSpace

// OSKLayoutAZERTY is [gamewidget.OSKLayoutAZERTY].
const OSKLayoutAZERTY = gamewidget.OSKLayoutAZERTY

// OSKLayoutAuto is [gamewidget.OSKLayoutAuto].
const OSKLayoutAuto = gamewidget.OSKLayoutAuto

// OSKLayoutNumeric is [gamewidget.OSKLayoutNumeric].
const OSKLayoutNumeric = gamewidget.OSKLayoutNumeric

// OSKLayoutQWERTY is [gamewidget.OSKLayoutQWERTY].
const OSKLayoutQWERTY = gamewidget.OSKLayoutQWERTY

// ParentalGateKeyBackspace is [gamewidget.ParentalGateKeyBackspace].
const ParentalGateKeyBackspace = gamewidget.ParentalGateKeyBackspace

// ParentalGateKeyBody is [gamewidget.ParentalGateKeyBody].
const ParentalGateKeyBody = gamewidget.ParentalGateKeyBody

// ParentalGateKeyCancel is [gamewidget.ParentalGateKeyCancel].
const ParentalGateKeyCancel = gamewidget.ParentalGateKeyCancel

// ParentalGateKeyChallengeMulAdd is [gamewidget.ParentalGateKeyChallengeMulAdd].
const ParentalGateKeyChallengeMulAdd = gamewidget.ParentalGateKeyChallengeMulAdd

// ParentalGateKeyChallengeMulSub is [gamewidget.ParentalGateKeyChallengeMulSub].
const ParentalGateKeyChallengeMulSub = gamewidget.ParentalGateKeyChallengeMulSub

// ParentalGateKeyClear is [gamewidget.ParentalGateKeyClear].
const ParentalGateKeyClear = gamewidget.ParentalGateKeyClear

// ParentalGateKeyPlaceholder is [gamewidget.ParentalGateKeyPlaceholder].
const ParentalGateKeyPlaceholder = gamewidget.ParentalGateKeyPlaceholder

// ParentalGateKeySubmit is [gamewidget.ParentalGateKeySubmit].
const ParentalGateKeySubmit = gamewidget.ParentalGateKeySubmit

// ParentalGateKeyTitle is [gamewidget.ParentalGateKeyTitle].
const ParentalGateKeyTitle = gamewidget.ParentalGateKeyTitle

// ParentalGateKeyWrongAnswer is [gamewidget.ParentalGateKeyWrongAnswer].
const ParentalGateKeyWrongAnswer = gamewidget.ParentalGateKeyWrongAnswer

// PointerCancel is [gamewidget.PointerCancel].
const PointerCancel = gamewidget.PointerCancel

// PointerDefault is [gamewidget.PointerDefault].
const PointerDefault = gamewidget.PointerDefault

// PointerDown is [gamewidget.PointerDown].
const PointerDown = gamewidget.PointerDown

// PointerIgnore is [gamewidget.PointerIgnore].
const PointerIgnore = gamewidget.PointerIgnore

// PointerMove is [gamewidget.PointerMove].
const PointerMove = gamewidget.PointerMove

// PointerPass is [gamewidget.PointerPass].
const PointerPass = gamewidget.PointerPass

// PointerStop is [gamewidget.PointerStop].
const PointerStop = gamewidget.PointerStop

// PointerUp is [gamewidget.PointerUp].
const PointerUp = gamewidget.PointerUp

// PresetChromaticGlitch is [gamewidget.PresetChromaticGlitch].
const PresetChromaticGlitch = gamewidget.PresetChromaticGlitch

// PresetDissolve is [gamewidget.PresetDissolve].
const PresetDissolve = gamewidget.PresetDissolve

// PresetNeonGlowBorder is [gamewidget.PresetNeonGlowBorder].
const PresetNeonGlowBorder = gamewidget.PresetNeonGlowBorder

// PresetRadialCooldownGlow is [gamewidget.PresetRadialCooldownGlow].
const PresetRadialCooldownGlow = gamewidget.PresetRadialCooldownGlow

// PresetSheenSweep is [gamewidget.PresetSheenSweep].
const PresetSheenSweep = gamewidget.PresetSheenSweep

// ScaleExpand is [gamewidget.ScaleExpand].
const ScaleExpand = gamewidget.ScaleExpand

// ScaleFill is [gamewidget.ScaleFill].
const ScaleFill = gamewidget.ScaleFill

// ScaleFit is [gamewidget.ScaleFit].
const ScaleFit = gamewidget.ScaleFit

// ScaleInteger is [gamewidget.ScaleInteger].
const ScaleInteger = gamewidget.ScaleInteger

// ScaleLetterbox is [gamewidget.ScaleLetterbox].
const ScaleLetterbox = gamewidget.ScaleLetterbox

// ScaleStretch is [gamewidget.ScaleStretch].
const ScaleStretch = gamewidget.ScaleStretch

// ScreenFormatVersion is [gamewidget.ScreenFormatVersion].
const ScreenFormatVersion = gamewidget.ScreenFormatVersion

// ScreenMaterialAuto is [gamewidget.ScreenMaterialAuto].
const ScreenMaterialAuto = gamewidget.ScreenMaterialAuto

// ScreenMaterialFill is [gamewidget.ScreenMaterialFill].
const ScreenMaterialFill = gamewidget.ScreenMaterialFill

// ScreenMaterialShade is [gamewidget.ScreenMaterialShade].
const ScreenMaterialShade = gamewidget.ScreenMaterialShade

// ScreenMinVersion is [gamewidget.ScreenMinVersion].
const ScreenMinVersion = gamewidget.ScreenMinVersion

// ScreenOrientationAny is [gamewidget.ScreenOrientationAny].
const ScreenOrientationAny = gamewidget.ScreenOrientationAny

// ScreenOrientationLandscape is [gamewidget.ScreenOrientationLandscape].
const ScreenOrientationLandscape = gamewidget.ScreenOrientationLandscape

// ScreenOrientationPortrait is [gamewidget.ScreenOrientationPortrait].
const ScreenOrientationPortrait = gamewidget.ScreenOrientationPortrait

// ScreenScaleExpand is [gamewidget.ScreenScaleExpand].
const ScreenScaleExpand = gamewidget.ScreenScaleExpand

// ScreenScaleFill is [gamewidget.ScreenScaleFill].
const ScreenScaleFill = gamewidget.ScreenScaleFill

// ScreenScaleFit is [gamewidget.ScreenScaleFit].
const ScreenScaleFit = gamewidget.ScreenScaleFit

// ScreenScaleInteger is [gamewidget.ScreenScaleInteger].
const ScreenScaleInteger = gamewidget.ScreenScaleInteger

// ScreenScaleStretch is [gamewidget.ScreenScaleStretch].
const ScreenScaleStretch = gamewidget.ScreenScaleStretch

// ScreenSchemaComment is [gamewidget.ScreenSchemaComment].
const ScreenSchemaComment = gamewidget.ScreenSchemaComment

// ScreenSchemaCommentV2 is [gamewidget.ScreenSchemaCommentV2].
const ScreenSchemaCommentV2 = gamewidget.ScreenSchemaCommentV2

// ScreenSchemaURL is [gamewidget.ScreenSchemaURL].
const ScreenSchemaURL = gamewidget.ScreenSchemaURL

// ScreenSchemaURLV2 is [gamewidget.ScreenSchemaURLV2].
const ScreenSchemaURLV2 = gamewidget.ScreenSchemaURLV2

// ScrollCenter is [gamewidget.ScrollCenter].
const ScrollCenter = gamewidget.ScrollCenter

// ScrollEnd is [gamewidget.ScrollEnd].
const ScrollEnd = gamewidget.ScrollEnd

// ScrollNearest is [gamewidget.ScrollNearest].
const ScrollNearest = gamewidget.ScrollNearest

// ScrollStart is [gamewidget.ScrollStart].
const ScrollStart = gamewidget.ScrollStart

// ScrollbarAlways is [gamewidget.ScrollbarAlways].
const ScrollbarAlways = gamewidget.ScrollbarAlways

// ScrollbarAuto is [gamewidget.ScrollbarAuto].
const ScrollbarAuto = gamewidget.ScrollbarAuto

// ScrollbarNever is [gamewidget.ScrollbarNever].
const ScrollbarNever = gamewidget.ScrollbarNever

// SettingsCustomReduceFlashes is [gamewidget.SettingsCustomReduceFlashes].
//
// Deprecated: Use save.AccessibilitySettings.ReduceFlashes directly.
//
//lint:ignore SA1019 gameui forwards every gamewidget identifier, deprecated ones included
const SettingsCustomReduceFlashes = gamewidget.SettingsCustomReduceFlashes

// SettingsCustomResolution is [gamewidget.SettingsCustomResolution].
const SettingsCustomResolution = gamewidget.SettingsCustomResolution

// SettingsTabAbout is [gamewidget.SettingsTabAbout].
const SettingsTabAbout = gamewidget.SettingsTabAbout

// SettingsTabAccessibility is [gamewidget.SettingsTabAccessibility].
const SettingsTabAccessibility = gamewidget.SettingsTabAccessibility

// SettingsTabAudio is [gamewidget.SettingsTabAudio].
const SettingsTabAudio = gamewidget.SettingsTabAudio

// SettingsTabControls is [gamewidget.SettingsTabControls].
const SettingsTabControls = gamewidget.SettingsTabControls

// SettingsTabLanguage is [gamewidget.SettingsTabLanguage].
const SettingsTabLanguage = gamewidget.SettingsTabLanguage

// SettingsTabVideo is [gamewidget.SettingsTabVideo].
const SettingsTabVideo = gamewidget.SettingsTabVideo

// SeverityError is [gamewidget.SeverityError].
const SeverityError = gamewidget.SeverityError

// SeverityWarning is [gamewidget.SeverityWarning].
const SeverityWarning = gamewidget.SeverityWarning

// SizeFitText is [gamewidget.SizeFitText].
const SizeFitText = gamewidget.SizeFitText

// SizeFixed is [gamewidget.SizeFixed].
const SizeFixed = gamewidget.SizeFixed

// SplitHorizontal is [gamewidget.SplitHorizontal].
const SplitHorizontal = gamewidget.SplitHorizontal

// SplitVertical is [gamewidget.SplitVertical].
const SplitVertical = gamewidget.SplitVertical

// StyleBoxFlat is [gamewidget.StyleBoxFlat].
const StyleBoxFlat = gamewidget.StyleBoxFlat

// StyleBoxImage is [gamewidget.StyleBoxImage].
const StyleBoxImage = gamewidget.StyleBoxImage

// StyleBoxLine is [gamewidget.StyleBoxLine].
const StyleBoxLine = gamewidget.StyleBoxLine

// StyleBoxShader is [gamewidget.StyleBoxShader].
const StyleBoxShader = gamewidget.StyleBoxShader

// StylePartCheck is [gamewidget.StylePartCheck].
const StylePartCheck = gamewidget.StylePartCheck

// StylePartFill is [gamewidget.StylePartFill].
const StylePartFill = gamewidget.StylePartFill

// StylePartKnob is [gamewidget.StylePartKnob].
const StylePartKnob = gamewidget.StylePartKnob

// StylePartThumb is [gamewidget.StylePartThumb].
const StylePartThumb = gamewidget.StylePartThumb

// StylePartTrack is [gamewidget.StylePartTrack].
const StylePartTrack = gamewidget.StylePartTrack

// StyleTypeButton is [gamewidget.StyleTypeButton].
const StyleTypeButton = gamewidget.StyleTypeButton

// StyleTypeLabel is [gamewidget.StyleTypeLabel].
const StyleTypeLabel = gamewidget.StyleTypeLabel

// StyleTypeList is [gamewidget.StyleTypeList].
const StyleTypeList = gamewidget.StyleTypeList

// StyleTypePanel is [gamewidget.StyleTypePanel].
const StyleTypePanel = gamewidget.StyleTypePanel

// StyleTypeProgressBar is [gamewidget.StyleTypeProgressBar].
const StyleTypeProgressBar = gamewidget.StyleTypeProgressBar

// StyleTypeScrollbar is [gamewidget.StyleTypeScrollbar].
const StyleTypeScrollbar = gamewidget.StyleTypeScrollbar

// StyleTypeSlider is [gamewidget.StyleTypeSlider].
const StyleTypeSlider = gamewidget.StyleTypeSlider

// StyleTypeTextField is [gamewidget.StyleTypeTextField].
const StyleTypeTextField = gamewidget.StyleTypeTextField

// StyleTypeToggle is [gamewidget.StyleTypeToggle].
const StyleTypeToggle = gamewidget.StyleTypeToggle

// SubViewport3DAuto is [gamewidget.SubViewport3DAuto].
const SubViewport3DAuto = gamewidget.SubViewport3DAuto

// SubViewport3DGPU is [gamewidget.SubViewport3DGPU].
const SubViewport3DGPU = gamewidget.SubViewport3DGPU

// SubViewport3DInteractionNone is [gamewidget.SubViewport3DInteractionNone].
const SubViewport3DInteractionNone = gamewidget.SubViewport3DInteractionNone

// SubViewport3DInteractionOrbit is [gamewidget.SubViewport3DInteractionOrbit].
const SubViewport3DInteractionOrbit = gamewidget.SubViewport3DInteractionOrbit

// SubViewport3DInteractionTurntable is [gamewidget.SubViewport3DInteractionTurntable].
const SubViewport3DInteractionTurntable = gamewidget.SubViewport3DInteractionTurntable

// SubViewport3DPresetCustom is [gamewidget.SubViewport3DPresetCustom].
const SubViewport3DPresetCustom = gamewidget.SubViewport3DPresetCustom

// SubViewport3DPresetMinimap is [gamewidget.SubViewport3DPresetMinimap].
const SubViewport3DPresetMinimap = gamewidget.SubViewport3DPresetMinimap

// SubViewport3DPresetScene is [gamewidget.SubViewport3DPresetScene].
const SubViewport3DPresetScene = gamewidget.SubViewport3DPresetScene

// SubViewport3DPresetTurntable is [gamewidget.SubViewport3DPresetTurntable].
const SubViewport3DPresetTurntable = gamewidget.SubViewport3DPresetTurntable

// SubViewport3DSoftware is [gamewidget.SubViewport3DSoftware].
const SubViewport3DSoftware = gamewidget.SubViewport3DSoftware

// SubViewport3DUpdateAlways is [gamewidget.SubViewport3DUpdateAlways].
const SubViewport3DUpdateAlways = gamewidget.SubViewport3DUpdateAlways

// SubViewport3DUpdateOnDemand is [gamewidget.SubViewport3DUpdateOnDemand].
const SubViewport3DUpdateOnDemand = gamewidget.SubViewport3DUpdateOnDemand

// ToggleCheckbox is [gamewidget.ToggleCheckbox].
const ToggleCheckbox = gamewidget.ToggleCheckbox

// ToggleSwitch is [gamewidget.ToggleSwitch].
const ToggleSwitch = gamewidget.ToggleSwitch

// TooltipAnchorWidget is [gamewidget.TooltipAnchorWidget].
const TooltipAnchorWidget = gamewidget.TooltipAnchorWidget

// TooltipFollowPointer is [gamewidget.TooltipFollowPointer].
const TooltipFollowPointer = gamewidget.TooltipFollowPointer

// UIMaterialAuto is [gamewidget.UIMaterialAuto].
const UIMaterialAuto = gamewidget.UIMaterialAuto

// UIMaterialFill is [gamewidget.UIMaterialFill].
const UIMaterialFill = gamewidget.UIMaterialFill

// UIMaterialShade is [gamewidget.UIMaterialShade].
const UIMaterialShade = gamewidget.UIMaterialShade

// Vertical is [gamewidget.Vertical].
const Vertical = gamewidget.Vertical

// ErrUnresolvedScreen is [gamewidget.ErrUnresolvedScreen].
var ErrUnresolvedScreen = gamewidget.ErrUnresolvedScreen

// AccessibleNodeForScreenNode calls [gamewidget.AccessibleNodeForScreenNode].
func AccessibleNodeForScreenNode(n gamewidget.ScreenNodeDoc, localizedText string) gamewidget.AccessibleNode {
	return gamewidget.AccessibleNodeForScreenNode(n, localizedText)
}

// ApplyBindingsToActions calls [gamewidget.ApplyBindingsToActions].
func ApplyBindingsToActions(a *input.Actions, bindings map[string][]string, preserveRegions bool) {
	gamewidget.ApplyBindingsToActions(a, bindings, preserveRegions)
}

// ApplyInputAssistsToActions calls [gamewidget.ApplyInputAssistsToActions].
func ApplyInputAssistsToActions(a *input.Actions, s save.Settings) {
	gamewidget.ApplyInputAssistsToActions(a, s)
}

// ApplySettingsResolution calls [gamewidget.ApplySettingsResolution].
func ApplySettingsResolution(v *screen.Video, s save.Settings, resolutions ...gamewidget.SettingsResolution) {
	gamewidget.ApplySettingsResolution(v, s, resolutions...)
}

// BitmapFontMeasurer calls [gamewidget.BitmapFontMeasurer].
func BitmapFontMeasurer(font *text.Font) gamewidget.TextMeasurer {
	return gamewidget.BitmapFontMeasurer(font)
}

// Bool calls [gamewidget.Bool].
func Bool(v bool) *bool {
	return gamewidget.Bool(v)
}

// BuildScreen calls [gamewidget.BuildScreen].
func BuildScreen(doc *gamewidget.ScreenDoc, opts gamewidget.ScreenBuildOptions) (*gamewidget.BuiltScreen, error) {
	return gamewidget.BuildScreen(doc, opts)
}

// CheckScreen calls [gamewidget.CheckScreen].
func CheckScreen(doc *gamewidget.ScreenDoc, opts gamewidget.ScreenCheckOptions) []gamewidget.ScreenIssue {
	return gamewidget.CheckScreen(doc, opts)
}

// ChromaticGlitch calls [gamewidget.ChromaticGlitch].
func ChromaticGlitch(uniforms ...core.Uniforms) *gamewidget.UIMaterial {
	return gamewidget.ChromaticGlitch(uniforms...)
}

// ControllerReconnectPanel calls [gamewidget.ControllerReconnectPanel].
func ControllerReconnectPanel(cfg gamewidget.ControllerReconnectConfig) core.Node {
	return gamewidget.ControllerReconnectPanel(cfg)
}

// CreditsOverlay calls [gamewidget.CreditsOverlay].
func CreditsOverlay(cx *core.Scope, cfg gamewidget.CreditsOverlayConfig) core.Node {
	return gamewidget.CreditsOverlay(cx, cfg)
}

// DefaultAgeGateText calls [gamewidget.DefaultAgeGateText].
func DefaultAgeGateText() gamewidget.AgeGateText {
	return gamewidget.DefaultAgeGateText()
}

// DefaultConsentText calls [gamewidget.DefaultConsentText].
func DefaultConsentText() gamewidget.ConsentText {
	return gamewidget.DefaultConsentText()
}

// DefaultCreditsText calls [gamewidget.DefaultCreditsText].
func DefaultCreditsText() gamewidget.CreditsText {
	return gamewidget.DefaultCreditsText()
}

// DefaultFirstLaunchSettingsText calls [gamewidget.DefaultFirstLaunchSettingsText].
func DefaultFirstLaunchSettingsText() gamewidget.FirstLaunchSettingsText {
	return gamewidget.DefaultFirstLaunchSettingsText()
}

// DefaultParentalGateText calls [gamewidget.DefaultParentalGateText].
func DefaultParentalGateText() gamewidget.ParentalGateText {
	return gamewidget.DefaultParentalGateText()
}

// DefaultSettingsText calls [gamewidget.DefaultSettingsText].
func DefaultSettingsText() gamewidget.SettingsText {
	return gamewidget.DefaultSettingsText()
}

// DefaultSubViewport3DOrbit calls [gamewidget.DefaultSubViewport3DOrbit].
func DefaultSubViewport3DOrbit() gamewidget.SubViewport3DOrbit {
	return gamewidget.DefaultSubViewport3DOrbit()
}

// DefaultTheme calls [gamewidget.DefaultTheme].
func DefaultTheme() gamewidget.Theme {
	return gamewidget.DefaultTheme()
}

// DesktopTitleBarDevicesFor calls [gamewidget.DesktopTitleBarDevicesFor].
func DesktopTitleBarDevicesFor(designW float32, designH float32) []gamewidget.DeviceProfile {
	return gamewidget.DesktopTitleBarDevicesFor(designW, designH)
}

// Dissolve calls [gamewidget.Dissolve].
func Dissolve(uniforms ...core.Uniforms) *gamewidget.UIMaterial {
	return gamewidget.Dissolve(uniforms...)
}

// DrawFocusRing calls [gamewidget.DrawFocusRing].
func DrawFocusRing(d *core.Drawing, bounds core.Bounds, radius float32, style *gamewidget.FocusRingStyle, theme *gamewidget.Theme) {
	gamewidget.DrawFocusRing(d, bounds, radius, style, theme)
}

// DrawingTextMeasurer calls [gamewidget.DrawingTextMeasurer].
func DrawingTextMeasurer(d *core.Drawing) gamewidget.TextMeasurer {
	return gamewidget.DrawingTextMeasurer(d)
}

// EffectivePointerFilter calls [gamewidget.EffectivePointerFilter].
func EffectivePointerFilter(w gamewidget.Widget) gamewidget.PointerFilter {
	return gamewidget.EffectivePointerFilter(w)
}

// EncodeScreen calls [gamewidget.EncodeScreen].
func EncodeScreen(doc *gamewidget.ScreenDoc) ([]byte, error) {
	return gamewidget.EncodeScreen(doc)
}

// FilterASCII calls [gamewidget.FilterASCII].
func FilterASCII(r rune) bool {
	return gamewidget.FilterASCII(r)
}

// FilterAlphanumeric calls [gamewidget.FilterAlphanumeric].
func FilterAlphanumeric(r rune) bool {
	return gamewidget.FilterAlphanumeric(r)
}

// FilterDigits calls [gamewidget.FilterDigits].
func FilterDigits(r rune) bool {
	return gamewidget.FilterDigits(r)
}

// FilterPrintable calls [gamewidget.FilterPrintable].
func FilterPrintable(r rune) bool {
	return gamewidget.FilterPrintable(r)
}

// FirstLaunchComplete calls [gamewidget.FirstLaunchComplete].
func FirstLaunchComplete(settings save.Settings) bool {
	return gamewidget.FirstLaunchComplete(settings)
}

// Float32 calls [gamewidget.Float32].
func Float32(v float32) *float32 {
	return gamewidget.Float32(v)
}

// FormatBackdropMaterial calls [gamewidget.FormatBackdropMaterial].
func FormatBackdropMaterial(m core.BackdropMaterial) string {
	return gamewidget.FormatBackdropMaterial(m)
}

// FormatBindingLabel calls [gamewidget.FormatBindingLabel].
func FormatBindingLabel(token string) string {
	return gamewidget.FormatBindingLabel(token)
}

// FormatBindingLabelForDevice calls [gamewidget.FormatBindingLabelForDevice].
func FormatBindingLabelForDevice(cx *core.Scope, token string, device input.DeviceKind) string {
	return gamewidget.FormatBindingLabelForDevice(cx, token, device)
}

// FormatBindingToken calls [gamewidget.FormatBindingToken].
func FormatBindingToken(in input.Input) string {
	return gamewidget.FormatBindingToken(in)
}

// GamepadButtonToken calls [gamewidget.GamepadButtonToken].
func GamepadButtonToken(b gamepad.Button) string {
	return gamewidget.GamepadButtonToken(b)
}

// GridRects calls [gamewidget.GridRects].
func GridRects(count int, columns int, bounds core.Bounds, spacing float32) []core.Bounds {
	return gamewidget.GridRects(count, columns, bounds, spacing)
}

// HighContrastTheme calls [gamewidget.HighContrastTheme].
func HighContrastTheme() gamewidget.Theme {
	return gamewidget.HighContrastTheme()
}

// InputAssistsFromSettings calls [gamewidget.InputAssistsFromSettings].
func InputAssistsFromSettings(s save.Settings, toggleable ...string) input.Assists {
	return gamewidget.InputAssistsFromSettings(s, toggleable...)
}

// LevelSelectItems calls [gamewidget.LevelSelectItems].
func LevelSelectItems(m progression.Manifest, packID string, p progression.Progress, ctx progression.UnlockContext, locale string) []gamewidget.LevelSelectItem {
	return gamewidget.LevelSelectItems(m, packID, p, ctx, locale)
}

// LoadScreenFS calls [gamewidget.LoadScreenFS].
func LoadScreenFS(fsys fs.FS, name string) (*gamewidget.ScreenDoc, error) {
	return gamewidget.LoadScreenFS(fsys, name)
}

// MarshalCreditsFile calls [gamewidget.MarshalCreditsFile].
func MarshalCreditsFile(f gamewidget.CreditsFile) ([]byte, error) {
	return gamewidget.MarshalCreditsFile(f)
}

// MeasureScreenText calls [gamewidget.MeasureScreenText].
func MeasureScreenText(text string, fontSize float32) (float32, float32) {
	return gamewidget.MeasureScreenText(text, fontSize)
}

// MeasureWidget calls [gamewidget.MeasureWidget].
func MeasureWidget(w gamewidget.Widget, theme *gamewidget.Theme) core.Size {
	return gamewidget.MeasureWidget(w, theme)
}

// MenuAt calls [gamewidget.MenuAt].
func MenuAt(owner core.Bounds) gamewidget.MenuOptions {
	return gamewidget.MenuAt(owner)
}

// MenuAtPoint calls [gamewidget.MenuAtPoint].
func MenuAtPoint(p core.Point) gamewidget.MenuOptions {
	return gamewidget.MenuAtPoint(p)
}

// MenuSheet calls [gamewidget.MenuSheet].
func MenuSheet() gamewidget.MenuOptions {
	return gamewidget.MenuSheet()
}

// NeonGlowBorder calls [gamewidget.NeonGlowBorder].
func NeonGlowBorder(uniforms ...core.Uniforms) *gamewidget.UIMaterial {
	return gamewidget.NeonGlowBorder(uniforms...)
}

// NewAboutPanel calls [gamewidget.NewAboutPanel].
func NewAboutPanel(cfg gamewidget.AboutPanelConfig) *gamewidget.AboutPanel {
	return gamewidget.NewAboutPanel(cfg)
}

// NewAgeGateScreen calls [gamewidget.NewAgeGateScreen].
func NewAgeGateScreen(cfg gamewidget.AgeGateScreenConfig) *gamewidget.AgeGateScreen {
	return gamewidget.NewAgeGateScreen(cfg)
}

// NewAnchorOverlay calls [gamewidget.NewAnchorOverlay].
func NewAnchorOverlay(cx *core.Scope) *gamewidget.AnchorOverlay {
	return gamewidget.NewAnchorOverlay(cx)
}

// NewBackdropFallback calls [gamewidget.NewBackdropFallback].
func NewBackdropFallback() *gamewidget.BackdropFallback {
	return gamewidget.NewBackdropFallback()
}

// NewBackdropOverlay calls [gamewidget.NewBackdropOverlay].
func NewBackdropOverlay(cx *core.Scope) *gamewidget.BackdropOverlay {
	return gamewidget.NewBackdropOverlay(cx)
}

// NewMinimapCamera calls [gamewidget.NewMinimapCamera].
func NewMinimapCamera(target math3d.Vec3, height, orthoHeight, aspect float32) *scene3d.Camera {
	return gamewidget.NewMinimapCamera(target, height, orthoHeight, aspect)
}

// NewSubViewport3D calls [gamewidget.NewSubViewport3D].
func NewSubViewport3D(renderer gamewidget.SubViewport3DRenderer) *gamewidget.SubViewport3D {
	return gamewidget.NewSubViewport3D(renderer)
}

// NewSubViewport3DOverlay calls [gamewidget.NewSubViewport3DOverlay].
func NewSubViewport3DOverlay(cx *core.Scope) *gamewidget.SubViewport3DOverlay {
	return gamewidget.NewSubViewport3DOverlay(cx)
}

// NewBindings calls [gamewidget.NewBindings].
func NewBindings() *gamewidget.Bindings {
	return gamewidget.NewBindings()
}

// NewCameraViewportProjection calls [gamewidget.NewCameraViewportProjection].
func NewCameraViewportProjection(camX float32, camY float32, zoom float32, viewW float32, viewH float32, vp gamewidget.Viewport) gamewidget.WorldProjection {
	return gamewidget.NewCameraViewportProjection(camX, camY, zoom, viewW, viewH, vp)
}

// NewCanvasQuitConfirmation calls [gamewidget.NewCanvasQuitConfirmation].
func NewCanvasQuitConfirmation(opts gamewidget.CanvasQuitConfirmationOptions) *gamewidget.CanvasQuitConfirmation {
	return gamewidget.NewCanvasQuitConfirmation(opts)
}

// NewColorButton calls [gamewidget.NewColorButton].
func NewColorButton(initial core.Color) *gamewidget.ColorButton {
	return gamewidget.NewColorButton(initial)
}

// NewColorPicker calls [gamewidget.NewColorPicker].
func NewColorPicker(initial core.Color) *gamewidget.ColorPicker {
	return gamewidget.NewColorPicker(initial)
}

// NewConsentScreen calls [gamewidget.NewConsentScreen].
func NewConsentScreen(cfg gamewidget.ConsentScreenConfig) *gamewidget.ConsentScreen {
	return gamewidget.NewConsentScreen(cfg)
}

// NewConsentSettingsSection calls [gamewidget.NewConsentSettingsSection].
func NewConsentSettingsSection(cfg gamewidget.ConsentSettingsConfig) *gamewidget.ConsentSettingsSection {
	return gamewidget.NewConsentSettingsSection(cfg)
}

// NewCreditsScreen calls [gamewidget.NewCreditsScreen].
func NewCreditsScreen(cfg gamewidget.CreditsScreenConfig) *gamewidget.CreditsScreen {
	return gamewidget.NewCreditsScreen(cfg)
}

// NewFirstLaunchSettings calls [gamewidget.NewFirstLaunchSettings].
func NewFirstLaunchSettings(cfg gamewidget.FirstLaunchSettingsConfig) *gamewidget.FirstLaunchSettings {
	return gamewidget.NewFirstLaunchSettings(cfg)
}

// NewHealthAdvisoryScreen calls [gamewidget.NewHealthAdvisoryScreen].
func NewHealthAdvisoryScreen(cfg gamewidget.HealthAdvisoryConfig) *gamewidget.HealthAdvisoryScreen {
	return gamewidget.NewHealthAdvisoryScreen(cfg)
}

// NewLayers calls [gamewidget.NewLayers].
func NewLayers(base *gamewidget.Root) *gamewidget.Layers {
	return gamewidget.NewLayers(base)
}

// NewOnScreenKeyboard calls [gamewidget.NewOnScreenKeyboard].
func NewOnScreenKeyboard(layout gamewidget.OSKLayout, theme *gamewidget.Theme) *gamewidget.OnScreenKeyboard {
	return gamewidget.NewOnScreenKeyboard(layout, theme)
}

// NewPaintMaterial calls [gamewidget.NewPaintMaterial].
func NewPaintMaterial(paint core.ShaderPaint) *gamewidget.UIMaterial {
	return gamewidget.NewPaintMaterial(paint)
}

// NewParentalGate calls [gamewidget.NewParentalGate].
func NewParentalGate(cfg gamewidget.ParentalGateConfig) *gamewidget.ParentalGate {
	return gamewidget.NewParentalGate(cfg)
}

// NewRoot calls [gamewidget.NewRoot].
func NewRoot(child gamewidget.Widget) *gamewidget.Root {
	return gamewidget.NewRoot(child)
}

// NewSettingsMenu calls [gamewidget.NewSettingsMenu].
func NewSettingsMenu(cfg gamewidget.SettingsMenuConfig) *gamewidget.SettingsMenu {
	return gamewidget.NewSettingsMenu(cfg)
}

// NewShaderMaterial calls [gamewidget.NewShaderMaterial].
func NewShaderMaterial(program *core.ShaderProgram, uniforms core.Uniforms, images ...core.ImageSource) *gamewidget.UIMaterial {
	return gamewidget.NewShaderMaterial(program, uniforms, images...)
}

// NewSpatialNavigator calls [gamewidget.NewSpatialNavigator].
func NewSpatialNavigator(root *gamewidget.Root) *gamewidget.SpatialNavigator {
	return gamewidget.NewSpatialNavigator(root)
}

// NewSpinBox calls [gamewidget.NewSpinBox].
func NewSpinBox(minVal float64, maxVal float64, step float64) *gamewidget.SpinBox {
	return gamewidget.NewSpinBox(minVal, maxVal, step)
}

// NewSplitContainer calls [gamewidget.NewSplitContainer].
func NewSplitContainer(orientation gamewidget.SplitOrientation, first gamewidget.Widget, second gamewidget.Widget) *gamewidget.SplitContainer {
	return gamewidget.NewSplitContainer(orientation, first, second)
}

// NewTree calls [gamewidget.NewTree].
func NewTree(items ...*gamewidget.TreeItem) *gamewidget.Tree {
	return gamewidget.NewTree(items...)
}

// NewViewport calls [gamewidget.NewViewport].
func NewViewport(virtualW float32, virtualH float32, mode gamewidget.ScaleMode) gamewidget.Viewport {
	return gamewidget.NewViewport(virtualW, virtualH, mode)
}

// NewWorldAnchor calls [gamewidget.NewWorldAnchor].
func NewWorldAnchor(id string, worldX float32, worldY float32, view func(*core.Scope) core.View) *gamewidget.WorldAnchor {
	return gamewidget.NewWorldAnchor(id, worldX, worldY, view)
}

// NewWorldProjection calls [gamewidget.NewWorldProjection].
func NewWorldProjection(worldToScreen func(worldX float32, worldY float32) (screenX float32, screenY float32), screenBounds core.Bounds) gamewidget.WorldProjection {
	return gamewidget.NewWorldProjection(worldToScreen, screenBounds)
}

// NineSliceStateFrame calls [gamewidget.NineSliceStateFrame].
func NineSliceStateFrame(normal *gamewidget.NineSlice, hover *gamewidget.NineSlice, pressed *gamewidget.NineSlice, disabled *gamewidget.NineSlice) gamewidget.FrameDrawer {
	return gamewidget.NineSliceStateFrame(normal, hover, pressed, disabled)
}

// NormalizeTextInput calls [gamewidget.NormalizeTextInput].
func NormalizeTextInput(text string, options gamewidget.TextInputOptions) string {
	return gamewidget.NormalizeTextInput(text, options)
}

// OSKLayoutForLocale calls [gamewidget.OSKLayoutForLocale].
func OSKLayoutForLocale(locale string, kind gamewidget.KeyboardKind) gamewidget.OSKLayout {
	return gamewidget.OSKLayoutForLocale(locale, kind)
}

// ParseAspectStretch calls [gamewidget.ParseAspectStretch].
func ParseAspectStretch(s string) (gamewidget.AspectStretch, bool) {
	return gamewidget.ParseAspectStretch(s)
}

// ParseBackdropMaterial calls [gamewidget.ParseBackdropMaterial].
func ParseBackdropMaterial(s string) (core.BackdropMaterial, bool) {
	return gamewidget.ParseBackdropMaterial(s)
}

// ParseSubViewport3DCameraPreset calls [gamewidget.ParseSubViewport3DCameraPreset].
func ParseSubViewport3DCameraPreset(s string) (gamewidget.SubViewport3DCameraPreset, bool) {
	return gamewidget.ParseSubViewport3DCameraPreset(s)
}

// ParseSubViewport3DInteraction calls [gamewidget.ParseSubViewport3DInteraction].
func ParseSubViewport3DInteraction(s string) (gamewidget.SubViewport3DInteraction, bool) {
	return gamewidget.ParseSubViewport3DInteraction(s)
}

// ParseSubViewport3DMode calls [gamewidget.ParseSubViewport3DMode].
func ParseSubViewport3DMode(s string) (gamewidget.SubViewport3DMode, bool) {
	return gamewidget.ParseSubViewport3DMode(s)
}

// ParseSubViewport3DUpdateMode calls [gamewidget.ParseSubViewport3DUpdateMode].
func ParseSubViewport3DUpdateMode(s string) (gamewidget.SubViewport3DUpdateMode, bool) {
	return gamewidget.ParseSubViewport3DUpdateMode(s)
}

// ParseBindingToken calls [gamewidget.ParseBindingToken].
func ParseBindingToken(token string) (input.Input, bool) {
	return gamewidget.ParseBindingToken(token)
}

// ParseCreditsFile calls [gamewidget.ParseCreditsFile].
func ParseCreditsFile(data []byte) (gamewidget.CreditsFile, error) {
	return gamewidget.ParseCreditsFile(data)
}

// ParseFillMode calls [gamewidget.ParseFillMode].
func ParseFillMode(s string) (gamewidget.FillMode, bool) {
	return gamewidget.ParseFillMode(s)
}

// ParseJustify calls [gamewidget.ParseJustify].
func ParseJustify(s string) (gamewidget.Justify, bool) {
	return gamewidget.ParseJustify(s)
}

// ParseKeyboardKind calls [gamewidget.ParseKeyboardKind].
func ParseKeyboardKind(s string) (gamewidget.KeyboardKind, bool) {
	return gamewidget.ParseKeyboardKind(s)
}

// ParsePointerFilter calls [gamewidget.ParsePointerFilter].
func ParsePointerFilter(value string) (gamewidget.PointerFilter, bool) {
	return gamewidget.ParsePointerFilter(value)
}

// ParseScreen calls [gamewidget.ParseScreen].
func ParseScreen(data []byte) (*gamewidget.ScreenDoc, error) {
	return gamewidget.ParseScreen(data)
}

// ParseScrollDirection calls [gamewidget.ParseScrollDirection].
func ParseScrollDirection(s string) (gamewidget.ScrollDirection, bool) {
	return gamewidget.ParseScrollDirection(s)
}

// ParseScrollbarVisibility calls [gamewidget.ParseScrollbarVisibility].
func ParseScrollbarVisibility(s string) (gamewidget.ScrollbarVisibility, bool) {
	return gamewidget.ParseScrollbarVisibility(s)
}

// ParseSettingsResolution calls [gamewidget.ParseSettingsResolution].
func ParseSettingsResolution(id string) (int, int, bool) {
	return gamewidget.ParseSettingsResolution(id)
}

// ParseSplitOrientation calls [gamewidget.ParseSplitOrientation].
func ParseSplitOrientation(s string) (gamewidget.SplitOrientation, bool) {
	return gamewidget.ParseSplitOrientation(s)
}

// ParseToggleStyle calls [gamewidget.ParseToggleStyle].
func ParseToggleStyle(s string) (gamewidget.ToggleStyle, bool) {
	return gamewidget.ParseToggleStyle(s)
}

// ParseUIMaterialMode calls [gamewidget.ParseUIMaterialMode].
func ParseUIMaterialMode(s string) (gamewidget.UIMaterialMode, bool) {
	return gamewidget.ParseUIMaterialMode(s)
}

// ParseUIMaterialPreset calls [gamewidget.ParseUIMaterialPreset].
func ParseUIMaterialPreset(s string) (gamewidget.UIMaterialPreset, bool) {
	return gamewidget.ParseUIMaterialPreset(s)
}

// PlaceMenu calls [gamewidget.PlaceMenu].
func PlaceMenu(owner core.Bounds, safe core.Bounds, width core.Points, height core.Points) gamewidget.MenuPlacement {
	return gamewidget.PlaceMenu(owner, safe, width, height)
}

// PlaceMenuSheet calls [gamewidget.PlaceMenuSheet].
func PlaceMenuSheet(safe core.Bounds, height core.Points) gamewidget.MenuPlacement {
	return gamewidget.PlaceMenuSheet(safe, height)
}

// PlaceSubmenu calls [gamewidget.PlaceSubmenu].
func PlaceSubmenu(parentItem core.Bounds, safe core.Bounds, width core.Points, height core.Points) gamewidget.MenuPlacement {
	return gamewidget.PlaceSubmenu(parentItem, safe, width, height)
}

// PlaceTooltip calls [gamewidget.PlaceTooltip].
func PlaceTooltip(size core.Size, anchor core.Bounds, pointer core.Point, placement gamewidget.TooltipPlacement, offset core.Point, safe core.Bounds) gamewidget.TooltipPlacementResult {
	return gamewidget.PlaceTooltip(size, anchor, pointer, placement, offset, safe)
}

// PortraitReferenceDevices calls [gamewidget.PortraitReferenceDevices].
func PortraitReferenceDevices() []gamewidget.DeviceProfile {
	return gamewidget.PortraitReferenceDevices()
}

// PortraitReferenceDevicesFor calls [gamewidget.PortraitReferenceDevicesFor].
func PortraitReferenceDevicesFor(designW float32, designH float32) []gamewidget.DeviceProfile {
	return gamewidget.PortraitReferenceDevicesFor(designW, designH)
}

// PresetShader calls [gamewidget.PresetShader].
func PresetShader(preset gamewidget.UIMaterialPreset) (*core.ShaderProgram, error) {
	return gamewidget.PresetShader(preset)
}

// PresetShaderSource calls [gamewidget.PresetShaderSource].
func PresetShaderSource(preset gamewidget.UIMaterialPreset) (string, bool) {
	return gamewidget.PresetShaderSource(preset)
}

// RadialCooldownGlow calls [gamewidget.RadialCooldownGlow].
func RadialCooldownGlow(uniforms ...core.Uniforms) *gamewidget.UIMaterial {
	return gamewidget.RadialCooldownGlow(uniforms...)
}

// ReferenceDevices calls [gamewidget.ReferenceDevices].
func ReferenceDevices() []gamewidget.DeviceProfile {
	return gamewidget.ReferenceDevices()
}

// ReferenceDevicesFor calls [gamewidget.ReferenceDevicesFor].
func ReferenceDevicesFor(designW float32, designH float32) []gamewidget.DeviceProfile {
	return gamewidget.ReferenceDevicesFor(designW, designH)
}

// ResolvePointerFilter calls [gamewidget.ResolvePointerFilter].
func ResolvePointerFilter(filter gamewidget.PointerFilter, hit bool) gamewidget.PointerResult {
	return gamewidget.ResolvePointerFilter(filter, hit)
}

// ResolveScreen calls [gamewidget.ResolveScreen].
func ResolveScreen(doc *gamewidget.ScreenDoc, fsys fs.FS) (*gamewidget.ScreenDoc, error) {
	return gamewidget.ResolveScreen(doc, fsys)
}

// SDFFontMeasurer calls [gamewidget.SDFFontMeasurer].
func SDFFontMeasurer(font *text.SDFFont) gamewidget.TextMeasurer {
	return gamewidget.SDFFontMeasurer(font)
}

// ScreenSchemaCommentFor calls [gamewidget.ScreenSchemaCommentFor].
func ScreenSchemaCommentFor(version int) string {
	return gamewidget.ScreenSchemaCommentFor(version)
}

// SetFirstLaunchComplete calls [gamewidget.SetFirstLaunchComplete].
func SetFirstLaunchComplete(settings *save.Settings, complete bool) {
	gamewidget.SetFirstLaunchComplete(settings, complete)
}

// SetSettingsReduceFlashes calls [gamewidget.SetSettingsReduceFlashes].
//
// Deprecated: Set save.AccessibilitySettings.ReduceFlashes directly.
func SetSettingsReduceFlashes(s *save.Settings, reduce bool) {
	gamewidget.SetSettingsReduceFlashes(s, reduce)
}

// SetSettingsResolution calls [gamewidget.SetSettingsResolution].
func SetSettingsResolution(s *save.Settings, id string) {
	gamewidget.SetSettingsResolution(s, id)
}

// SetWidgetBounds calls [gamewidget.SetWidgetBounds].
func SetWidgetBounds(w gamewidget.Widget, bounds core.Bounds) {
	gamewidget.SetWidgetBounds(w, bounds)
}

// SettingsReduceFlashesFrom calls [gamewidget.SettingsReduceFlashesFrom].
//
// Deprecated: Read save.AccessibilitySettings.ReduceFlashes directly.
func SettingsReduceFlashesFrom(s save.Settings) bool {
	return gamewidget.SettingsReduceFlashesFrom(s)
}

// SettingsResolutionFrom calls [gamewidget.SettingsResolutionFrom].
func SettingsResolutionFrom(s save.Settings) string {
	return gamewidget.SettingsResolutionFrom(s)
}

// SheenSweep calls [gamewidget.SheenSweep].
func SheenSweep(uniforms ...core.Uniforms) *gamewidget.UIMaterial {
	return gamewidget.SheenSweep(uniforms...)
}

// StyleParts calls [gamewidget.StyleParts].
func StyleParts(typeName string) []string {
	return gamewidget.StyleParts(typeName)
}

// StyleTypes calls [gamewidget.StyleTypes].
func StyleTypes() []string {
	return gamewidget.StyleTypes()
}

// UIMaterialPresets calls [gamewidget.UIMaterialPresets].
func UIMaterialPresets() []gamewidget.UIMaterialPreset {
	return gamewidget.UIMaterialPresets()
}

// UniformCorners calls [gamewidget.UniformCorners].
func UniformCorners(r float32) gamewidget.CornerRadii {
	return gamewidget.UniformCorners(r)
}

// ValidateBindings calls [gamewidget.ValidateBindings].
func ValidateBindings(doc *gamewidget.ScreenDoc, bindings *gamewidget.Bindings) error {
	return gamewidget.ValidateBindings(doc, bindings)
}

// ValidateScreen calls [gamewidget.ValidateScreen].
func ValidateScreen(doc *gamewidget.ScreenDoc) error {
	return gamewidget.ValidateScreen(doc)
}

// WidgetBackdrop calls [gamewidget.WidgetBackdrop].
func WidgetBackdrop(w gamewidget.Widget) *gamewidget.BackdropEffect {
	return gamewidget.WidgetBackdrop(w)
}

// WidgetMaterial calls [gamewidget.WidgetMaterial].
func WidgetMaterial(w gamewidget.Widget) *gamewidget.UIMaterial {
	return gamewidget.WidgetMaterial(w)
}

// WidgetTransform calls [gamewidget.WidgetTransform].
func WidgetTransform(w gamewidget.Widget) *gamewidget.Transform {
	return gamewidget.WidgetTransform(w)
}
