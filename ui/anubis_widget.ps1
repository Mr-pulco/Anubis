param(
    [string]$BaseUrl = "http://127.0.0.1:8080"
)

Add-Type -AssemblyName PresentationFramework
Add-Type -AssemblyName PresentationCore
Add-Type -AssemblyName WindowsBase
Add-Type -AssemblyName System.Net.Http

$xaml = @"
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation"
        xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml"
        Title="Anubis Compagnon"
        AllowsTransparency="True"
        WindowStyle="None"
        Background="Transparent"
        Topmost="True"
        ShowInTaskbar="False"
        SizeToContent="WidthAndHeight"
        ResizeMode="NoResize">
  <StackPanel Margin="12" HorizontalAlignment="Center">
    <!-- Bulle de dialogue -->
    <Border x:Name="Bubble" Visibility="Collapsed" MaxWidth="280" Margin="0,0,0,6"
            Padding="10,8" CornerRadius="10" Background="#EB161922" BorderBrush="#FFD4A843" BorderThickness="1.3">
      <Border.Effect>
        <DropShadowEffect BlurRadius="12" ShadowDepth="3" Opacity="0.65" Color="#000000"/>
      </Border.Effect>
      <TextBlock x:Name="BubbleText" Foreground="#FFF1F5F9" FontFamily="Segoe UI" FontSize="12.5"
                 TextWrapping="Wrap" LineHeight="18"/>
    </Border>

    <!-- Champ de saisie rapide au clic -->
    <Border x:Name="PromptBox" Visibility="Collapsed" Width="265" Margin="0,0,0,6"
            Padding="6" CornerRadius="9" Background="#F2181C26" BorderBrush="#FF60A5FA" BorderThickness="1.3">
      <Grid>
        <Grid.ColumnDefinitions>
          <ColumnDefinition Width="*"/>
          <ColumnDefinition Width="Auto"/>
        </Grid.ColumnDefinitions>
        <TextBox x:Name="PromptInput" Grid.Column="0" Background="#FF0F131A" Foreground="#FFF1F5F9"
                 BorderBrush="#FF334155" BorderThickness="1" Padding="6,4" FontFamily="Segoe UI" FontSize="12"
                 CaretBrush="#FFD4A843" ToolTip="Entree pour envoyer, Echap pour fermer"/>
        <Button x:Name="SendQuickBtn" Grid.Column="1" Content="Go" Margin="5,0,0,0" Padding="9,4"
                Background="#FFD4A843" Foreground="#FF0F172A" FontWeight="Bold" BorderThickness="0" Cursor="Hand"/>
      </Grid>
    </Border>

    <!-- Personnage Anubis Pixel-Art articule -->
    <Grid x:Name="SpriteHost" HorizontalAlignment="Center" Cursor="Hand" RenderTransformOrigin="0.5,0.5">
      <Grid.RenderTransform>
        <TransformGroup>
          <ScaleTransform x:Name="SpriteFlip" ScaleX="1" ScaleY="1"/>
          <TranslateTransform x:Name="SpriteBounce" X="0" Y="0"/>
        </TransformGroup>
      </Grid.RenderTransform>
      <Canvas x:Name="AnubisCanvas" Width="110" Height="138" SnapsToDevicePixels="True"
              RenderOptions.EdgeMode="Aliased" Background="#01000000">

        <!-- Bras arriere + Croix Ankh (articule a l'epaule 32,62) -->
        <Canvas x:Name="ArmBackGroup">
          <Canvas.RenderTransform>
            <RotateTransform x:Name="ArmBackRot" Angle="0" CenterX="32" CenterY="62"/>
          </Canvas.RenderTransform>
          <Rectangle Canvas.Left="27.6" Canvas.Top="59.8" Width="9.2" Height="23.0" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="29.9" Canvas.Top="62.1" Width="6.9" Height="18.4" Fill="#FF2D3648"/>
          <Rectangle Canvas.Left="29.9" Canvas.Top="75.9" Width="6.9" Height="4.6" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="18.4" Canvas.Top="78.2" Width="9.2" Height="6.9" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="20.7" Canvas.Top="80.5" Width="4.6" Height="2.3" Fill="#FF1E293B"/>
          <Rectangle Canvas.Left="20.7" Canvas.Top="85.1" Width="4.6" Height="11.5" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="16.1" Canvas.Top="87.4" Width="13.8" Height="2.3" Fill="#FFEAB308"/>
        </Canvas>

        <!-- Jambe gauche + sandale (articulee a la hanche 43,108) -->
        <Canvas x:Name="LegLeftGroup">
          <Canvas.RenderTransform>
            <RotateTransform x:Name="LegLeftRot" Angle="0" CenterX="43" CenterY="108"/>
          </Canvas.RenderTransform>
          <Rectangle Canvas.Left="39.1" Canvas.Top="108.1" Width="9.2" Height="20.7" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="41.4" Canvas.Top="108.1" Width="6.9" Height="18.4" Fill="#FF2D3648"/>
          <Rectangle Canvas.Left="36.8" Canvas.Top="126.5" Width="13.8" Height="4.6" Fill="#FFEAB308"/>
        </Canvas>

        <!-- Jambe droite + sandale (articulee a la hanche 59,108) -->
        <Canvas x:Name="LegRightGroup">
          <Canvas.RenderTransform>
            <RotateTransform x:Name="LegRightRot" Angle="0" CenterX="59" CenterY="108"/>
          </Canvas.RenderTransform>
          <Rectangle Canvas.Left="55.2" Canvas.Top="108.1" Width="9.2" Height="20.7" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="57.5" Canvas.Top="108.1" Width="6.9" Height="18.4" Fill="#FF364156"/>
          <Rectangle Canvas.Left="55.2" Canvas.Top="126.5" Width="13.8" Height="4.6" Fill="#FFEAB308"/>
        </Canvas>

        <!-- Torse + Collier + Pagne -->
        <Canvas x:Name="TorsoGroup">
          <Rectangle Canvas.Left="34.5" Canvas.Top="50.6" Width="34.5" Height="9.2" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="36.8" Canvas.Top="57.5" Width="29.9" Height="2.3" Fill="#FFB45309"/>
          <Rectangle Canvas.Left="41.4" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FF38BDF8"/>
          <Rectangle Canvas.Left="50.6" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FFEF4444"/>
          <Rectangle Canvas.Left="59.8" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FF38BDF8"/>

          <Rectangle Canvas.Left="36.8" Canvas.Top="59.8" Width="29.9" Height="25.3" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="39.1" Canvas.Top="59.8" Width="25.3" Height="23.0" Fill="#FF2D3648"/>
          <Rectangle Canvas.Left="43.7" Canvas.Top="62.1" Width="16.1" Height="6.9" Fill="#FF3B475E"/>

          <Rectangle Canvas.Left="36.8" Canvas.Top="82.8" Width="29.9" Height="6.9" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="48.3" Canvas.Top="82.8" Width="6.9" Height="6.9" Fill="#FF38BDF8"/>
          <Rectangle Canvas.Left="36.8" Canvas.Top="89.7" Width="29.9" Height="18.4" Fill="#FF94A3B8"/>
          <Rectangle Canvas.Left="39.1" Canvas.Top="89.7" Width="25.3" Height="16.1" Fill="#FFF1F5F9"/>
          <Rectangle Canvas.Left="48.3" Canvas.Top="89.7" Width="9.2" Height="20.7" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="50.6" Canvas.Top="92.0" Width="4.6" Height="13.8" Fill="#FF1D4ED8"/>
        </Canvas>

        <!-- Tete articulee (coiffe, oreilles, crane, museau, oeil, machoire) -->
        <Canvas x:Name="HeadGroup">
          <Canvas.RenderTransform>
            <TransformGroup>
              <RotateTransform x:Name="HeadRot" Angle="0" CenterX="50" CenterY="50"/>
              <TranslateTransform x:Name="HeadBob" X="0" Y="0"/>
            </TransformGroup>
          </Canvas.RenderTransform>
          <!-- Oreille arriere -->
          <Rectangle Canvas.Left="34.5" Canvas.Top="6.9" Width="6.9" Height="23.0" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="36.8" Canvas.Top="4.6" Width="4.6" Height="4.6" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="36.8" Canvas.Top="9.2" Width="4.6" Height="20.7" Fill="#FF2D3648"/>
          <!-- Oreille avant -->
          <Rectangle Canvas.Left="43.7" Canvas.Top="4.6" Width="9.2" Height="25.3" Fill="#FF64748B"/>
          <Rectangle Canvas.Left="46.0" Canvas.Top="2.3" Width="4.6" Height="4.6" Fill="#FFD4A843"/>
          <Rectangle Canvas.Left="46.0" Canvas.Top="6.9" Width="4.6" Height="23.0" Fill="#FF2D3648"/>
          <Rectangle Canvas.Left="48.3" Canvas.Top="9.2" Width="2.3" Height="18.4" Fill="#FFEAB308"/>
          <!-- Coiffe Nemes bleu & or -->
          <Rectangle Canvas.Left="25.3" Canvas.Top="32.2" Width="18.4" Height="29.9" Fill="#FF64748B"/>
          <Rectangle Canvas.Left="27.6" Canvas.Top="34.5" Width="16.1" Height="25.3" Fill="#FF1D4ED8"/>
          <Rectangle Canvas.Left="23.0" Canvas.Top="43.7" Width="6.9" Height="18.4" Fill="#FF1E40AF"/>
          <Rectangle Canvas.Left="27.6" Canvas.Top="36.8" Width="16.1" Height="2.3" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="25.3" Canvas.Top="43.7" Width="16.1" Height="2.3" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="23.0" Canvas.Top="50.6" Width="18.4" Height="2.3" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="25.3" Canvas.Top="57.5" Width="16.1" Height="2.3" Fill="#FFEAB308"/>
          <!-- Crane & museau -->
          <Rectangle Canvas.Left="39.1" Canvas.Top="27.6" Width="27.6" Height="23.0" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="41.4" Canvas.Top="29.9" Width="23.0" Height="18.4" Fill="#FF2D3648"/>
          <Rectangle Canvas.Left="41.4" Canvas.Top="29.9" Width="23.0" Height="4.6" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="62.1" Canvas.Top="34.5" Width="25.3" Height="9.2" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="64.4" Canvas.Top="36.8" Width="20.7" Height="6.9" Fill="#FF364156"/>
          <Rectangle Canvas.Left="64.4" Canvas.Top="36.8" Width="16.1" Height="2.3" Fill="#FF4B5975"/>
          <Rectangle Canvas.Left="85.1" Canvas.Top="34.5" Width="4.6" Height="6.9" Fill="#FF0F172A"/>
          <Rectangle Canvas.Left="85.1" Canvas.Top="34.5" Width="2.3" Height="2.3" Fill="#FF94A3B8"/>
          <!-- Machoire animee -->
          <Canvas x:Name="JawGroup">
            <Canvas.RenderTransform>
              <TranslateTransform x:Name="JawOffset" X="0" Y="0"/>
            </Canvas.RenderTransform>
            <Rectangle Canvas.Left="62.1" Canvas.Top="43.7" Width="20.7" Height="4.6" Fill="#FF475569"/>
            <Rectangle Canvas.Left="62.1" Canvas.Top="43.7" Width="18.4" Height="2.3" Fill="#FF242C3B"/>
          </Canvas>
          <!-- Oeil reactif -->
          <Rectangle Canvas.Left="52.9" Canvas.Top="34.5" Width="11.5" Height="6.9" Fill="#FF0F172A"/>
          <Rectangle Canvas.Left="50.6" Canvas.Top="36.8" Width="2.3" Height="2.3" Fill="#FFEAB308"/>
          <Rectangle Canvas.Left="64.4" Canvas.Top="36.8" Width="2.3" Height="2.3" Fill="#FFEAB308"/>
          <Rectangle x:Name="AnubisEye" Canvas.Left="55.2" Canvas.Top="34.5" Width="6.9" Height="4.6" Fill="#FFFBBF24"/>
        </Canvas>

        <!-- Bras avant (articule a l'epaule 70,62) -->
        <Canvas x:Name="ArmFrontGroup">
          <Canvas.RenderTransform>
            <RotateTransform x:Name="ArmFrontRot" Angle="0" CenterX="70" CenterY="62"/>
          </Canvas.RenderTransform>
          <Rectangle Canvas.Left="66.7" Canvas.Top="59.8" Width="9.2" Height="23.0" Fill="#FF52607A"/>
          <Rectangle Canvas.Left="66.7" Canvas.Top="62.1" Width="6.9" Height="18.4" Fill="#FF364156"/>
          <Rectangle Canvas.Left="66.7" Canvas.Top="75.9" Width="6.9" Height="4.6" Fill="#FFEAB308"/>
        </Canvas>

        <!-- Orbe d'ame (pour nourrir Anubis) -->
        <Canvas x:Name="SoulOrb" Visibility="Collapsed">
          <Canvas.RenderTransform>
            <TranslateTransform x:Name="SoulPos" X="100" Y="42"/>
          </Canvas.RenderTransform>
          <Rectangle Canvas.Left="0" Canvas.Top="0" Width="10" Height="10" Fill="#5538BDF8" RadiusX="5" RadiusY="5"/>
          <Rectangle Canvas.Left="2" Canvas.Top="2" Width="6" Height="6" Fill="#FF7DD3FC" RadiusX="3" RadiusY="3"/>
          <Rectangle Canvas.Left="3.5" Canvas.Top="3.5" Width="3" Height="3" Fill="#FFFFFFFF" RadiusX="1.5" RadiusY="1.5"/>
        </Canvas>

      </Canvas>
    </Grid>
  </StackPanel>
</Window>
"@

$reader = New-Object System.Xml.XmlNodeReader ([xml]$xaml)
$win = [Windows.Markup.XamlReader]::Load($reader)

$bubble       = $win.FindName("Bubble")
$bubbleText   = $win.FindName("BubbleText")
$promptBox    = $win.FindName("PromptBox")
$promptIn     = $win.FindName("PromptInput")
$sendBtn      = $win.FindName("SendQuickBtn")
$spriteHost   = $win.FindName("SpriteHost")
$spriteFlip   = $win.FindName("SpriteFlip")
$spriteBounce = $win.FindName("SpriteBounce")
$armBackRot   = $win.FindName("ArmBackRot")
$armFrontRot  = $win.FindName("ArmFrontRot")
$legLeftRot   = $win.FindName("LegLeftRot")
$legRightRot  = $win.FindName("LegRightRot")
$headRot      = $win.FindName("HeadRot")
$headBob      = $win.FindName("HeadBob")
$jawOffset    = $win.FindName("JawOffset")
$eye          = $win.FindName("AnubisEye")
$soulOrb      = $win.FindName("SoulOrb")
$soulPos      = $win.FindName("SoulPos")
$anubisCanvas = $win.FindName("AnubisCanvas")

# Garde le personnage fixe a l'ecran quand une bulle ou la barre de saisie apparait/disparait
$win.Add_SizeChanged({
    param($s, $e)
    if ($e.PreviousSize.Width -le 0 -or $e.PreviousSize.Height -le 0) { return }
    $dw = $e.NewSize.Width - $e.PreviousSize.Width
    $dh = $e.NewSize.Height - $e.PreviousSize.Height
    if ([Math]::Abs($dw) -gt 0.1) { $win.Left -= ($dw / 2.0) }
    if ([Math]::Abs($dh) -gt 0.1) { $win.Top  -= $dh }
})

function Get-AllRectangles($parent) {
    $list = @()
    if ($parent -is [System.Windows.Shapes.Rectangle]) {
        $list += $parent
    } elseif ($parent -is [System.Windows.Controls.Panel]) {
        foreach ($ch in $parent.Children) {
            $list += Get-AllRectangles $ch
        }
    }
    return $list
}

$script:spriteRects = Get-AllRectangles $anubisCanvas
foreach ($r in $script:spriteRects) {
    if ($r.Name -ne "AnubisEye" -and $r.Fill -is [System.Windows.Media.SolidColorBrush]) {
        $r.Tag = $r.Fill.Color.ToString()
    }
}

$script:skinDefs = @{
    "classique" = @{
        Name = "Classique (Or & Lapis)"; WalkMul = 1.0; RoamMul = 1.0; CommentMul = 1.0; Stride = "normal"
        Eye = "#FBBF24"; Accent = "#FFD4A843"; Opacity = 1.0; Tone = ""
        Map = @{}
    }
    "cyber" = @{
        Name = "Cyber (Neon Cyan)"; WalkMul = 1.45; RoamMul = 0.72; CommentMul = 0.80; Stride = "brisk"
        Eye = "#38BDF8"; Accent = "#FF38BDF8"; Opacity = 1.0
        Tone = "Adopte un ton cyber-hacker vif, moderne et un peu nerveux."
        Map = @{
            "#FF2D3648" = "#FF0F172A"; "#FF364156" = "#FF1E293B"; "#FF242C3B" = "#FF090D16"
            "#FF52607A" = "#FF334155"; "#FF64748B" = "#FF475569"; "#FF3B475E" = "#FF1E293B"
            "#FF4B5975" = "#FF334155"; "#FF475569" = "#FF1E293B"
            "#FFEAB308" = "#FF22D3EE"; "#FFD4A843" = "#FF06B6D4"; "#FFB45309" = "#FF0E7490"
            "#FF1D4ED8" = "#FF0284C7"; "#FF1E40AF" = "#FF0369A1"
            "#FFF1F5F9" = "#FF1E293B"; "#FF94A3B8" = "#FF334155"
            "#FFEF4444" = "#FF22D3EE"
        }
    }
    "ombre" = @{
        Name = "Spectre (Pourpre)"; WalkMul = 0.65; RoamMul = 1.35; CommentMul = 1.30; Stride = "float"
        Eye = "#C084FC"; Accent = "#FFC084FC"; Opacity = 0.86
        Tone = "Adopte un ton mysterieux, calme et enigmatique de gardien des ombres."
        Map = @{
            "#FF2D3648" = "#FF09090B"; "#FF364156" = "#FF18181B"; "#FF242C3B" = "#FF050507"
            "#FF52607A" = "#FF27272A"; "#FF64748B" = "#FF3F3F46"; "#FF3B475E" = "#FF18181B"
            "#FFEAB308" = "#FFC084FC"; "#FFD4A843" = "#FFA855F7"; "#FFB45309" = "#FF7E22CE"
            "#FF1D4ED8" = "#FF581C87"; "#FF1E40AF" = "#FF3B0764"
            "#FFF1F5F9" = "#FF27272A"; "#FF94A3B8" = "#FF3F3F46"
            "#FF38BDF8" = "#FFE879F9"; "#FFEF4444" = "#FFA855F7"
        }
    }
    "solaire" = @{
        Name = "Re Solaire (Or & Rubis)"; WalkMul = 0.88; RoamMul = 1.0; CommentMul = 0.85; Stride = "royal"
        Eye = "#F87171"; Accent = "#FFF59E0B"; Opacity = 1.0
        Tone = "Adopte un ton royal, majestueux et un brin theatral comme un pharaon solaire."
        Map = @{
            "#FF2D3648" = "#FF78350F"; "#FF364156" = "#FF92400E"; "#FF242C3B" = "#FF451A03"
            "#FF52607A" = "#FFB45309"; "#FF64748B" = "#FFD97706"; "#FF3B475E" = "#FF92400E"
            "#FF4B5975" = "#FFB45309"; "#FF475569" = "#FF78350F"
            "#FFEAB308" = "#FFFACC15"; "#FFD4A843" = "#FFFDE047"; "#FFB45309" = "#FFCA8A04"
            "#FF1D4ED8" = "#FFDC2626"; "#FF1E40AF" = "#FF991B1B"
            "#FFF1F5F9" = "#FFFEF3C7"; "#FF94A3B8" = "#FFFDE68A"
            "#FF38BDF8" = "#FFF87171"
        }
    }
    "momie" = @{
        Name = "Momie (Lin & Emeraude)"; WalkMul = 0.68; RoamMul = 1.25; CommentMul = 1.15; Stride = "limp"
        Eye = "#4ADE80"; Accent = "#FF4ADE80"; Opacity = 1.0
        Tone = "Adopte un ton de vieille momie ronchon mais attachante, un peu fatiguee."
        Map = @{
            "#FF2D3648" = "#FFD6D3D1"; "#FF364156" = "#FFA8A29E"; "#FF242C3B" = "#FF78716C"
            "#FF52607A" = "#FF78716C"; "#FF64748B" = "#FFA8A29E"; "#FF3B475E" = "#FFE7E5E4"
            "#FF4B5975" = "#FFA8A29E"; "#FF475569" = "#FFA8A29E"
            "#FFEAB308" = "#FF10B981"; "#FFD4A843" = "#FF34D399"; "#FFB45309" = "#FF047857"
            "#FF1D4ED8" = "#FF059669"; "#FF1E40AF" = "#FF065F46"
            "#FFF1F5F9" = "#FFE7E5E4"; "#FF94A3B8" = "#FFA8A29E"
            "#FF38BDF8" = "#FF4ADE80"; "#FFEF4444" = "#FF10B981"
        }
    }
}
$script:skinMeta = $script:skinDefs["classique"]

function Apply-Skin([string]$skinId, [bool]$syncThemeColors = $false) {
    if (-not $script:skinDefs.ContainsKey($skinId)) { $skinId = "classique" }
    $def = $script:skinDefs[$skinId]
    $script:skinMeta = $def
    $bc = New-Object System.Windows.Media.BrushConverter
    foreach ($r in $script:spriteRects) {
        if ($r.Name -eq "AnubisEye" -or -not $r.Tag) { continue }
        $orig = [string]$r.Tag
        $target = if ($def.Map.ContainsKey($orig)) { [string]$def.Map[$orig] } else { $orig }
        try { $r.Fill = $bc.ConvertFromString($target) } catch {}
    }
    if ($syncThemeColors) {
        $script:cfg.eyeColor = [string]$def.Eye
        $script:cfg.bubbleAccent = [string]$def.Accent
        $script:cfg.opacity = [double]$def.Opacity
    }
}

$workArea = [System.Windows.SystemParameters]::WorkArea
$win.Left = $workArea.Right - 220
$win.Top  = $workArea.Bottom - 220

$script:voiceOn = $true
$script:companionOn = $true
$script:busy = $false
$script:speaking = $false
$script:dragging = $false
$script:rng = New-Object System.Random
$script:animPhase = 0.0
$script:targetLeft = $null
$script:targetTop  = $null
$script:soulsFed   = 0
$script:lastComplainAt = [DateTime]::MinValue
$script:eatingSoul = $false

$script:cfgFile = Join-Path $env:TEMP "anubis_widget_cfg.json"
$script:cfg = @{
    skin              = "classique"
    staticMode        = $false
    walkSpeed         = 5.5
    roamInterval      = 14
    roamRadius        = 240
    commentDelay      = 17
    firstCommentDelay = 3
    bubbleDuration    = 9
    bubbleWidth       = 280
    bubbleFontSize    = 12.5
    bubbleAccent      = "#FFD4A843"
    eyeColor          = "#FBBF24"
    widgetScale       = 1.0
    opacity           = 1.0
    topmost           = $true
    voiceOn           = $true
    companionOn       = $true
    complainOn        = $true
    shakeSensitivity  = 3
    doubleClickFeed   = $true
    blinkOn           = $true
    idleAnimOn        = $true
    startAtHome       = $false
    homeLeft          = -1.0
    homeTop           = -1.0
}

function Save-WidgetConfig {
    try {
        $script:cfg | ConvertTo-Json -Compress | Set-Content -Path $script:cfgFile -Encoding UTF8
    } catch {}
}

function Apply-WidgetConfig {
    Apply-Skin ([string]$script:cfg.skin) $false
    $win.Topmost = [bool]$script:cfg.topmost
    $op = [Math]::Min(1.0, [Math]::Max(0.35, [double]$script:cfg.opacity))
    $win.Opacity = $op
    $bw = [Math]::Min(440.0, [Math]::Max(200.0, [double]$script:cfg.bubbleWidth))
    $bubble.MaxWidth = $bw
    $fs = [Math]::Min(18.0, [Math]::Max(10.0, [double]$script:cfg.bubbleFontSize))
    $bubbleText.FontSize = $fs
    $bubbleText.LineHeight = [Math]::Round($fs * 1.44, 1)
    try {
        $bc = (New-Object System.Windows.Media.BrushConverter).ConvertFromString([string]$script:cfg.bubbleAccent)
        $bubble.BorderBrush = $bc
    } catch {}
    if (-not $script:busy -and -not $script:speaking -and -not $script:eatingSoul) {
        try { Set-EyeColor ([string]$script:cfg.eyeColor) } catch {}
    }
    $sc = [Math]::Min(1.8, [Math]::Max(0.6, [double]$script:cfg.widgetScale))
    $spriteHost.LayoutTransform = New-Object System.Windows.Media.ScaleTransform($sc, $sc)
    $script:voiceOn = [bool]$script:cfg.voiceOn
    $script:companionOn = [bool]$script:cfg.companionOn
    if ($script:cfg.staticMode) {
        $script:targetLeft = $null
        $script:targetTop  = $null
    }
}

function Load-WidgetConfig {
    if (Test-Path $script:cfgFile) {
        try {
            $d = Get-Content -Path $script:cfgFile -Raw -Encoding UTF8 | ConvertFrom-Json
            if ($d) {
                foreach ($k in @($script:cfg.Keys)) {
                    if ($null -ne $d.$k) { $script:cfg[$k] = $d.$k }
                }
            }
        } catch {}
    }
    Apply-WidgetConfig
    if ($script:cfg.startAtHome -and [double]$script:cfg.homeLeft -ge 0 -and [double]$script:cfg.homeTop -ge 0) {
        $win.Left = [double]$script:cfg.homeLeft
        $win.Top  = [double]$script:cfg.homeTop
    }
}

Load-WidgetConfig

$pool = [System.Management.Automation.Runspaces.RunspaceFactory]::CreateRunspacePool(1, 4)
$pool.Open()

function Start-BgTask([string]$code, [hashtable]$params, [scriptblock]$onDone) {
    $ps = [powershell]::Create()
    $ps.RunspacePool = $pool
    [void]$ps.AddScript($code)
    foreach ($k in $params.Keys) {
        [void]$ps.AddParameter($k, $params[$k])
    }
    $iar = $ps.BeginInvoke()
    $watch = New-Object System.Windows.Threading.DispatcherTimer
    $watch.Interval = [TimeSpan]::FromMilliseconds(40)
    $watch.Tag = @{ PS = $ps; IAR = $iar; Done = $onDone }
    $watch.Add_Tick({
        param($sender, $e)
        $t = $sender.Tag
        if ($t -ne $null -and $t.IAR.IsCompleted) {
            $sender.Stop()
            $res = $null
            $err = $null
            try { $res = $t.PS.EndInvoke($t.IAR) } catch { $err = $_ }
            $t.PS.Dispose()
            if ($t.Done -ne $null) { & $t.Done $res $err }
        }
    })
    $watch.Start()
}

function Set-EyeColor([string]$hex) {
    $brush = (New-Object System.Windows.Media.BrushConverter).ConvertFromString($hex)
    $eye.Fill = $brush
}

$script:pinnedBubble = $false

$hideTimer = New-Object System.Windows.Threading.DispatcherTimer
$hideTimer.Interval = [TimeSpan]::FromSeconds(8)
$hideTimer.Add_Tick({
    $hideTimer.Stop()
    $script:pinnedBubble = $false
    $bubble.Visibility = [System.Windows.Visibility]::Collapsed
})

$bubble.Add_MouseLeftButtonDown({
    param($s, $e)
    $e.Handled = $true
    $hideTimer.Stop()
    $script:pinnedBubble = $false
    $bubble.Visibility = [System.Windows.Visibility]::Collapsed
})

function Show-Bubble([string]$text, [int]$secs = 8) {
    if ([string]::IsNullOrWhiteSpace($text)) { return }
    $bubbleText.Text = $text
    $bubble.Visibility = [System.Windows.Visibility]::Visible
    $hideTimer.Stop()
    if ($secs -le 0) {
        $script:pinnedBubble = $true
    } else {
        $script:pinnedBubble = $false
        $hideTimer.Interval = [TimeSpan]::FromSeconds($secs)
        $hideTimer.Start()
    }
}

function Play-AnubisVoice([string]$text) {
    if (-not $script:voiceOn -or [string]::IsNullOrWhiteSpace($text)) { return }
    $clean = ($text -replace '```[\s\S]*?```', ' ') -replace '[`*_#>|]', ' '
    $clean = ($clean -replace '\s+', ' ').Trim()
    if ($clean.Length -lt 2) { return }
    $script:speaking = $true
    Set-EyeColor "#4ADE80"
    $code = @'
param($BaseUrl, $CleanText)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(30)
$payload = @{ text = $CleanText } | ConvertTo-Json -Compress
$content = New-Object System.Net.Http.StringContent($payload, [System.Text.Encoding]::UTF8, "application/json")
$resp = $http.PostAsync("$BaseUrl/v1/tts", $content).GetAwaiter().GetResult()
if ($resp.IsSuccessStatusCode) {
    $bytes = $resp.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult()
    $ms = New-Object System.IO.MemoryStream(,$bytes)
    $player = New-Object System.Media.SoundPlayer($ms)
    $player.PlaySync()
    $player.Dispose()
    $ms.Dispose()
}
$http.Dispose()
'@
    Start-BgTask $code @{ BaseUrl = $BaseUrl; CleanText = $clean } {
        param($r, $err)
        $script:speaking = $false
        $jawOffset.Y = 0
        Set-EyeColor ([string]$script:cfg.eyeColor)
    }
}

function Invoke-CompanionTick([bool]$force) {
    if ($script:busy) { return }
    if (-not $force -and (-not $script:companionOn -or $script:pinnedBubble)) { return }
    $script:busy = $true
    if ($force) { Set-EyeColor "#38BDF8" }
    $url = "$BaseUrl/v1/companion/tick?skin=$([Uri]::EscapeDataString([string]$script:cfg.skin))"
    if ($force) { $url += "&force=1" }
    $code = @'
param($Url)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(30)
$empty = New-Object System.Net.Http.StringContent("{}", [System.Text.Encoding]::UTF8, "application/json")
$resp = $http.PostAsync($Url, $empty).GetAwaiter().GetResult()
$raw = ""
if ($resp.IsSuccessStatusCode) {
    $raw = $resp.Content.ReadAsStringAsync().GetAwaiter().GetResult()
}
$http.Dispose()
return $raw
'@
    Start-BgTask $code @{ Url = $url } {
        param($res, $err)
        $script:busy = $false
        Set-EyeColor ([string]$script:cfg.eyeColor)
        if ($res -and $res.Count -gt 0 -and -not [string]::IsNullOrWhiteSpace([string]$res[0])) {
            try {
                $data = ([string]$res[0]) | ConvertFrom-Json
                if ($data.speak -and $data.text) {
                    $txt = [string]$data.text
                    Show-Bubble $txt ([int]$script:cfg.bubbleDuration)
                    Play-AnubisVoice $txt
                } elseif ($force) {
                    Show-Bubble "Je veille sur ton ecran." 4
                }
            } catch {}
        }
    }
}

function Send-QuickQuestion() {
    $q = $promptIn.Text.Trim()
    if ([string]::IsNullOrWhiteSpace($q) -or $script:busy) { return }
    $promptIn.Text = ""
    $promptBox.Visibility = [System.Windows.Visibility]::Collapsed
    $script:busy = $true
    Set-EyeColor "#38BDF8"
    Show-Bubble "..." 25
    $code = @'
param($BaseUrl, $Question)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(45)
$body = @{
    model = "anubis"
    stream = $false
    preset_id = "anubis_voice"
    agent_mode = $true
    require_confirm = $true
    enable_thinking = $false
    messages = @(@{ role = "user"; content = $Question })
} | ConvertTo-Json -Depth 4 -Compress
$content = New-Object System.Net.Http.StringContent($body, [System.Text.Encoding]::UTF8, "application/json")
$resp = $http.PostAsync("$BaseUrl/v1/chat/completions", $content).GetAwaiter().GetResult()
$out = ""
if ($resp.IsSuccessStatusCode) {
    $raw = $resp.Content.ReadAsStringAsync().GetAwaiter().GetResult()
    $d = $raw | ConvertFrom-Json
    $out = [string]$d.choices[0].message.content
} else {
    throw "HTTP $($resp.StatusCode)"
}
$http.Dispose()
return $out
'@
    Start-BgTask $code @{ BaseUrl = $BaseUrl; Question = $q } {
        param($res, $err)
        $script:busy = $false
        Set-EyeColor ([string]$script:cfg.eyeColor)
        if ($err -ne $null) {
            Show-Bubble "Erreur: $($err.Exception.Message)" 5
        } elseif ($res -and $res.Count -gt 0 -and -not [string]::IsNullOrWhiteSpace([string]$res[0])) {
            $ans = [string]$res[0]
            Show-Bubble $ans 0
            Play-AnubisVoice $ans
        } else {
            Show-Bubble "Pas de reponse du serveur." 4
        }
    }
}

$sendBtn.Add_Click({ Send-QuickQuestion })
$promptIn.Add_KeyDown({
    param($s, $e)
    if ($e.Key -eq [System.Windows.Input.Key]::Enter) {
        $e.Handled = $true
        Send-QuickQuestion
    } elseif ($e.Key -eq [System.Windows.Input.Key]::Escape) {
        $promptBox.Visibility = [System.Windows.Visibility]::Collapsed
    }
})

function Invoke-Complain([string]$kind) {
    if (-not $script:cfg.complainOn) { return }
    $now = [DateTime]::UtcNow
    if (($now - $script:lastComplainAt).TotalSeconds -lt 4.5) { return }
    $script:lastComplainAt = $now
    if ($kind -eq "shake") {
        Set-EyeColor "#F87171"
        $msgs = @(
            "Arrête de me secouer ! Mes vases canopes vont tomber !",
            "Hé ! Je ne suis pas un shaker !",
            "Tu veux finir sur la balance des âmes ou quoi ?!"
        )
    } else {
        Set-EyeColor "#FB923C"
        $msgs = @(
            "Doucement ! Tu me prends pour un projectile ?",
            "Ralentis un peu, mortel ! Je vais perdre mes bandelettes !",
            "Hé, pas si vite ! Tu veux me donner le tournis ?"
        )
    }
    $m = $msgs[$script:rng.Next(0, $msgs.Count)]
    Show-Bubble $m 5
    Play-AnubisVoice $m
}

function Feed-Soul() {
    if ($script:eatingSoul) { return }
    $script:eatingSoul = $true
    $script:soulsFed++
    $soulPos.X = 104.0
    $soulPos.Y = 38.0
    $soulOrb.Visibility = [System.Windows.Visibility]::Visible
    Set-EyeColor "#38BDF8"
    $jawOffset.Y = 5.0
    $stepTimer = New-Object System.Windows.Threading.DispatcherTimer
    $stepTimer.Interval = [TimeSpan]::FromMilliseconds(35)
    $stepTimer.Tag = 0
    $stepTimer.Add_Tick({
        param($sender, $e)
        $n = [int]$sender.Tag + 1
        $sender.Tag = $n
        $p = $n / 12.0
        $soulPos.X = 104.0 - ($p * 32.0)
        $soulPos.Y = 38.0 + [Math]::Sin($p * 3.14) * -8.0
        if ($n -ge 12) {
            $sender.Stop()
            $soulOrb.Visibility = [System.Windows.Visibility]::Collapsed
            $jawOffset.Y = 0.0
            $script:eatingSoul = $false
            Set-EyeColor ([string]$script:cfg.eyeColor)
            $lines = @(
                "Miam ! Une âme bien fraîche. Un peu salée mais ça passe.",
                "Encore une âme ! Elle pesait moins lourd qu'une plume.",
                "Délicieux... celle-là avait sûrement des dettes.",
                "Âme numéro $($script:soulsFed) digérée. Tu m'en donnes une autre ?"
            )
            $msg = $lines[$script:rng.Next(0, $lines.Count)]
            Show-Bubble $msg 6
            Play-AnubisVoice $msg
        }
    })
    $stepTimer.Start()
}

# Surveillance secousse & vitesse excessive pendant DragMove
$script:dragPrevL = 0.0
$script:dragPrevT = 0.0
$script:dragPrevAt = [DateTime]::UtcNow
$script:shakeFlips = 0
$script:lastDxSign = 0
$script:shakeResetAt = [DateTime]::UtcNow

$dragWatchTimer = New-Object System.Windows.Threading.DispatcherTimer
$dragWatchTimer.Interval = [TimeSpan]::FromMilliseconds(40)
$dragWatchTimer.Add_Tick({
    if (-not $script:dragging) { return }
    $now = [DateTime]::UtcNow
    $dt = ($now - $script:dragPrevAt).TotalSeconds
    if ($dt -le 0.005) { return }
    $dx = $win.Left - $script:dragPrevL
    $dy = $win.Top  - $script:dragPrevT
    $dist = [Math]::Sqrt($dx*$dx + $dy*$dy)
    $speed = $dist / $dt

    if ([Math]::Abs($dx) -gt 10) {
        $sign = if ($dx -gt 0) { 1 } else { -1 }
        if ($script:lastDxSign -ne 0 -and $sign -ne $script:lastDxSign) {
            if (($now - $script:shakeResetAt).TotalMilliseconds -gt 850) {
                $script:shakeFlips = 0
            }
            $script:shakeFlips++
            $script:shakeResetAt = $now
            $sens = [Math]::Max(2, [int]$script:cfg.shakeSensitivity)
            if ($script:shakeFlips -ge $sens) {
                $script:shakeFlips = 0
                Invoke-Complain "shake"
            }
        }
        $script:lastDxSign = $sign
    }
    if ($speed -gt 1450 -and $dist -gt 35) {
        Invoke-Complain "fast"
    }

    $script:dragPrevL = $win.Left
    $script:dragPrevT = $win.Top
    $script:dragPrevAt = $now
})

# Drag fluide vs clic simple / double-clic (nourrir)
$spriteHost.Add_MouseLeftButtonDown({
    param($s, $e)
    if ($e.ClickCount -eq 2 -and $script:cfg.doubleClickFeed) {
        Feed-Soul
        return
    }
    $script:dragging = $true
    $script:targetLeft = $null
    $script:targetTop  = $null
    $script:shakeFlips = 0
    $script:lastDxSign = 0
    $script:dragPrevL = $win.Left
    $script:dragPrevT = $win.Top
    $script:dragPrevAt = [DateTime]::UtcNow
    $oldL = $win.Left
    $oldT = $win.Top
    $dragWatchTimer.Start()
    try { $win.DragMove() } catch {}
    $dragWatchTimer.Stop()
    $script:dragging = $false
    if ([Math]::Abs($win.Left - $oldL) -lt 4 -and [Math]::Abs($win.Top - $oldT) -lt 4) {
        if ($promptBox.Visibility -eq [System.Windows.Visibility]::Visible) {
            $promptBox.Visibility = [System.Windows.Visibility]::Collapsed
        } else {
            $promptBox.Visibility = [System.Windows.Visibility]::Visible
            $promptIn.Focus() | Out-Null
        }
    }
})

# Zone d'exclusion (le widget ne peut pas s'y deplacer)
$script:zoneFile = Join-Path $env:TEMP "anubis_widget_zone.json"
$script:exclZone = $null

function Save-ExclusionZone {
    if ($script:exclZone -eq $null) {
        if (Test-Path $script:zoneFile) { Remove-Item $script:zoneFile -Force -ErrorAction SilentlyContinue }
        return
    }
    try {
        $script:exclZone | ConvertTo-Json -Compress | Set-Content -Path $script:zoneFile -Encoding UTF8
    } catch {}
}

function Load-ExclusionZone {
    if (-not (Test-Path $script:zoneFile)) { return }
    try {
        $d = Get-Content -Path $script:zoneFile -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($d -and $d.Right -gt $d.Left -and $d.Bottom -gt $d.Top) {
            $script:exclZone = @{
                Left   = [double]$d.Left
                Top    = [double]$d.Top
                Right  = [double]$d.Right
                Bottom = [double]$d.Bottom
            }
        }
    } catch {}
}

function Test-InExclusionZone([double]$winL, [double]$winT) {
    if ($script:exclZone -eq $null) { return $false }
    $w = [Math]::Max(134.0, [double]$win.ActualWidth)
    $h = [Math]::Max(162.0, [double]$win.ActualHeight)
    $wR = $winL + $w
    $wB = $winT + $h
    $z = $script:exclZone
    return ($wR -gt $z.Left -and $winL -lt $z.Right -and $wB -gt $z.Top -and $winT -lt $z.Bottom)
}

function Push-OutOfExclusionZone {
    if (-not (Test-InExclusionZone $win.Left $win.Top)) { return }
    $z = $script:exclZone
    $w = [Math]::Max(134.0, [double]$win.ActualWidth)
    $h = [Math]::Max(162.0, [double]$win.ActualHeight)
    $wa = [System.Windows.SystemParameters]::WorkArea
    $cands = @(
        @{ L = $z.Left - $w - 8; T = $win.Top },
        @{ L = $z.Right + 8;     T = $win.Top },
        @{ L = $win.Left;        T = $z.Top - $h - 8 },
        @{ L = $win.Left;        T = $z.Bottom + 8 }
    )
    $best = $null
    $bestDist = [double]::MaxValue
    foreach ($c in $cands) {
        $cl = [Math]::Min([Math]::Max($wa.Left + 8, $c.L), [Math]::Max($wa.Left + 8, $wa.Right - $w - 8))
        $ct = [Math]::Min([Math]::Max($wa.Top + 8, $c.T),  [Math]::Max($wa.Top + 8, $wa.Bottom - $h - 8))
        if (-not (Test-InExclusionZone $cl $ct)) {
            $d = [Math]::Abs($cl - $win.Left) + [Math]::Abs($ct - $win.Top)
            if ($d -lt $bestDist) { $bestDist = $d; $best = @{ L = $cl; T = $ct } }
        }
    }
    if ($best -ne $null) {
        $win.Left = $best.L
        $win.Top  = $best.T
    }
    $script:targetLeft = $null
    $script:targetTop  = $null
}

function Start-ZoneSelector {
    $ov = New-Object System.Windows.Window
    $ov.WindowStyle = [System.Windows.WindowStyle]::None
    $ov.AllowsTransparency = $true
    $ov.Topmost = $true
    $ov.ShowInTaskbar = $false
    $ov.Left   = [System.Windows.SystemParameters]::VirtualScreenLeft
    $ov.Top    = [System.Windows.SystemParameters]::VirtualScreenTop
    $ov.Width  = [System.Windows.SystemParameters]::VirtualScreenWidth
    $ov.Height = [System.Windows.SystemParameters]::VirtualScreenHeight
    $ov.Background = (New-Object System.Windows.Media.BrushConverter).ConvertFromString("#28000000")
    $ov.Cursor = [System.Windows.Input.Cursors]::Cross

    $cv = New-Object System.Windows.Controls.Canvas
    $cv.Background = [System.Windows.Media.Brushes]::Transparent
    $hint = New-Object System.Windows.Controls.Border
    $hint.IsHitTestVisible = $false
    $hint.Background = (New-Object System.Windows.Media.BrushConverter).ConvertFromString("#EB161922")
    $hint.BorderBrush = (New-Object System.Windows.Media.BrushConverter).ConvertFromString("#FFD4A843")
    $hint.BorderThickness = New-Object System.Windows.Thickness(1.5)
    $hint.CornerRadius = New-Object System.Windows.CornerRadius(8)
    $hint.Padding = New-Object System.Windows.Thickness(12, 6, 12, 6)
    $hintTxt = New-Object System.Windows.Controls.TextBlock
    $hintTxt.Text = "Clique-glisse pour tracer la zone interdite au widget (Echap ou clic droit pour annuler)"
    $hintTxt.Foreground = [System.Windows.Media.Brushes]::White
    $hintTxt.FontFamily = New-Object System.Windows.Media.FontFamily("Segoe UI")
    $hintTxt.FontSize = 13
    $hint.Child = $hintTxt
    [System.Windows.Controls.Canvas]::SetLeft($hint, [Math]::Max(20, ($ov.Width - 520) / 2))
    [System.Windows.Controls.Canvas]::SetTop($hint, 24)
    [void]$cv.Children.Add($hint)

    $rect = New-Object System.Windows.Shapes.Rectangle
    $rect.IsHitTestVisible = $false
    $rect.Stroke = (New-Object System.Windows.Media.BrushConverter).ConvertFromString("#FFEF4444")
    $rect.StrokeThickness = 2.0
    $rect.Fill = (New-Object System.Windows.Media.BrushConverter).ConvertFromString("#38EF4444")
    $rect.Visibility = [System.Windows.Visibility]::Collapsed
    [void]$cv.Children.Add($rect)

    $ov.Content = $cv
    $ov.Focusable = $true
    $script:zoneDragStart = $null

    $ov.Add_Loaded({
        $ov.Activate() | Out-Null
        $ov.Focus() | Out-Null
    })
    $ov.Add_MouseLeftButtonDown({
        param($s, $e)
        $script:zoneDragStart = $e.GetPosition($cv)
        [System.Windows.Controls.Canvas]::SetLeft($rect, $script:zoneDragStart.X)
        [System.Windows.Controls.Canvas]::SetTop($rect, $script:zoneDragStart.Y)
        $rect.Width = 0
        $rect.Height = 0
        $rect.Visibility = [System.Windows.Visibility]::Visible
        $ov.CaptureMouse() | Out-Null
    })
    $ov.Add_MouseMove({
        param($s, $e)
        if ($script:zoneDragStart -eq $null) { return }
        $p = $e.GetPosition($cv)
        $x = [Math]::Min($script:zoneDragStart.X, $p.X)
        $y = [Math]::Min($script:zoneDragStart.Y, $p.Y)
        $w = [Math]::Abs($p.X - $script:zoneDragStart.X)
        $h = [Math]::Abs($p.Y - $script:zoneDragStart.Y)
        [System.Windows.Controls.Canvas]::SetLeft($rect, $x)
        [System.Windows.Controls.Canvas]::SetTop($rect, $y)
        $rect.Width = $w
        $rect.Height = $h
    })
    $ov.Add_MouseLeftButtonUp({
        param($s, $e)
        if ($script:zoneDragStart -eq $null) { return }
        $ov.ReleaseMouseCapture()
        $p = $e.GetPosition($cv)
        $x = [Math]::Min($script:zoneDragStart.X, $p.X) + $ov.Left
        $y = [Math]::Min($script:zoneDragStart.Y, $p.Y) + $ov.Top
        $w = [Math]::Abs($p.X - $script:zoneDragStart.X)
        $h = [Math]::Abs($p.Y - $script:zoneDragStart.Y)
        $script:zoneDragStart = $null
        $ov.Close()
        if ($w -ge 20 -and $h -ge 20) {
            $script:exclZone = @{
                Left   = $x
                Top    = $y
                Right  = $x + $w
                Bottom = $y + $h
            }
            Save-ExclusionZone
            Push-OutOfExclusionZone
            Show-Bubble "Zone interdite enregistree. Je n'irai plus la." 4
        }
    })
    $ov.Add_MouseRightButtonDown({ $ov.Close() })
    $ov.Add_KeyDown({
        param($s, $e)
        if ($e.Key -eq [System.Windows.Input.Key]::Escape) { $ov.Close() }
    })
    $ov.ShowDialog() | Out-Null
}

Load-ExclusionZone

# Menu contextuel clic droit
$ctx = New-Object System.Windows.Controls.ContextMenu
$mFeed = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Donner une ame a manger" }
$mFeed.Add_Click({ Feed-Soul })
$mComment = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Commenter ce que je fais" }
$mComment.Add_Click({ Invoke-CompanionTick $true })
$mAsk = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Lui parler..." }
$mAsk.Add_Click({ $promptBox.Visibility = [System.Windows.Visibility]::Visible; $promptIn.Focus() | Out-Null })
$mVoice = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Voix ON / OFF" }
$mVoice.Add_Click({
    $script:voiceOn = -not $script:voiceOn
    Show-Bubble ($(if ($script:voiceOn) { "Voix activee." } else { "Voix coupee." })) 3
})
$mComp = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Veille autonome ON / OFF" }
$mComp.Add_Click({
    $script:companionOn = -not $script:companionOn
    Show-Bubble ($(if ($script:companionOn) { "Veille active." } else { "Veille en pause." })) 3
})
$mNet = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Acces Internet (Actus) ON / OFF" }
$mNet.Add_Click({
    $code = @'
param($BaseUrl)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(5)
$curRaw = $http.GetStringAsync("$BaseUrl/v1/companion/net").GetAwaiter().GetResult()
$cur = ($curRaw | ConvertFrom-Json).enabled
$next = -not [bool]$cur
$body = @{ enabled = $next } | ConvertTo-Json -Compress
$content = New-Object System.Net.Http.StringContent($body, [System.Text.Encoding]::UTF8, "application/json")
$resp = $http.PostAsync("$BaseUrl/v1/companion/net", $content).GetAwaiter().GetResult()
$out = $resp.Content.ReadAsStringAsync().GetAwaiter().GetResult()
$http.Dispose()
return $out
'@
    Start-BgTask $code @{ BaseUrl = $BaseUrl } {
        param($res, $err)
        if ($res -and $res.Count -gt 0) {
            try {
                $d = ([string]$res[0]) | ConvertFrom-Json
                if ($d.enabled) {
                    Show-Bubble "Acces Internet active : je peux suivre l'actu du jour." 4
                } else {
                    Show-Bubble "Acces Internet coupe." 3
                }
            } catch {}
        }
    }
})
$mExclSet = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Definir zone interdite (glisser)" }
$mExclSet.Add_Click({ Start-ZoneSelector })
$mExclClear = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Annuler zone interdite" }
$mExclClear.Add_Click({
    $script:exclZone = $null
    Save-ExclusionZone
    Show-Bubble "Zone interdite annulee." 3
})
$ctx.Add_Opened({
    $mExclClear.IsEnabled = ($script:exclZone -ne $null)
})
function Open-WidgetSettings {
    $sx = @"
<Window xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation"
        xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml"
        Title="Parametres Anubis Widget"
        Width="390" Height="560"
        WindowStartupLocation="CenterScreen"
        ResizeMode="NoResize"
        Topmost="True"
        Background="#FF12151E" Foreground="#FFF1F5F9"
        FontFamily="Segoe UI">
  <Grid Margin="14">
    <Grid.RowDefinitions>
      <RowDefinition Height="Auto"/>
      <RowDefinition Height="*"/>
      <RowDefinition Height="Auto"/>
    </Grid.RowDefinitions>

    <TextBlock Grid.Row="0" Text="Parametres du Widget Anubis" FontSize="15" FontWeight="Bold"
               Foreground="#FFD4A843" Margin="0,0,0,10"/>

    <ScrollViewer Grid.Row="1" VerticalScrollBarVisibility="Auto" Padding="0,0,6,0">
      <StackPanel>
        <TextBlock Text="SKIN &amp; PERSONNALITE" FontSize="11" FontWeight="Bold" Foreground="#FF94A3B8" Margin="0,2,0,4"/>
        <ComboBox x:Name="CbSkin" Background="#FF1E293B" Foreground="#FF0F172A" Margin="0,0,0,10">
          <ComboBoxItem Content="Classique (Or &amp; Lapis)" Tag="classique"/>
          <ComboBoxItem Content="Cyber (Neon Cyan - Rapide)" Tag="cyber"/>
          <ComboBoxItem Content="Spectre (Pourpre - Discret)" Tag="ombre"/>
          <ComboBoxItem Content="Re Solaire (Or &amp; Rubis - Royal)" Tag="solaire"/>
          <ComboBoxItem Content="Momie (Lin &amp; Emeraude - Grognon)" Tag="momie"/>
        </ComboBox>

        <TextBlock Text="DEPLACEMENT &amp; COMPORTEMENT" FontSize="11" FontWeight="Bold" Foreground="#FF94A3B8" Margin="0,4,0,6"/>
        <CheckBox x:Name="ChkStatic" Content="Mode statique (ne se deplace pas tout seul)" Foreground="#FFF1F5F9" Margin="0,3"/>
        <CheckBox x:Name="ChkTopmost" Content="Toujours au premier plan" Foreground="#FFF1F5F9" Margin="0,3"/>
        <CheckBox x:Name="ChkComplain" Content="Reagir si secoue ou deplace trop vite" Foreground="#FFF1F5F9" Margin="0,3"/>
        <CheckBox x:Name="ChkDblFeed" Content="Double-clic sur Anubis pour nourrir (ame)" Foreground="#FFF1F5F9" Margin="0,3"/>
        <CheckBox x:Name="ChkStartHome" Content="Demarrer a la position memorisee" Foreground="#FFF1F5F9" Margin="0,3"/>
        <Button x:Name="BtnSetHome" Content="Memoriser ma position actuelle" Margin="0,5,0,2" Padding="8,4" Background="#FF1E293B" Foreground="#FFD4A843" BorderThickness="0" HorizontalAlignment="Left" Cursor="Hand"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Vitesse de marche" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValWalk" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlWalk" Minimum="2" Maximum="14" SmallChange="0.5" LargeChange="1" TickFrequency="0.5" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Delai entre patrouilles (s)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValRoam" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlRoam" Minimum="5" Maximum="45" SmallChange="1" LargeChange="5" TickFrequency="1" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Rayon max de patrouille (px)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValRoamRad" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlRoamRad" Minimum="80" Maximum="600" SmallChange="20" LargeChange="40" TickFrequency="20" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Sensibilite secousse (allers-retours)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValShake" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlShake" Minimum="2" Maximum="8" SmallChange="1" LargeChange="1" TickFrequency="1" IsSnapToTickEnabled="True"/>

        <TextBlock Text="APPARENCE" FontSize="11" FontWeight="Bold" Foreground="#FF94A3B8" Margin="0,14,0,6"/>
        <DockPanel Margin="0,4,0,2">
          <TextBlock Text="Taille du widget" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValScale" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlScale" Minimum="0.6" Maximum="1.8" SmallChange="0.05" LargeChange="0.1" TickFrequency="0.05" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Opacite" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValOpacity" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlOpacity" Minimum="0.35" Maximum="1.0" SmallChange="0.05" LargeChange="0.1" TickFrequency="0.05" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Largeur max des bulles (px)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValBubbleW" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlBubbleW" Minimum="200" Maximum="440" SmallChange="10" LargeChange="20" TickFrequency="10" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Taille texte des bulles (pt)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValBubbleFS" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlBubbleFS" Minimum="10" Maximum="18" SmallChange="0.5" LargeChange="1" TickFrequency="0.5" IsSnapToTickEnabled="True"/>

        <TextBlock Text="Couleur bordure des bulles" Foreground="#FFE2E8F0" Margin="0,8,0,2"/>
        <ComboBox x:Name="CbAccent" Background="#FF1E293B" Foreground="#FF0F172A">
          <ComboBoxItem Content="Or Anubis" Tag="#FFD4A843"/>
          <ComboBoxItem Content="Bleu Cyber" Tag="#FF60A5FA"/>
          <ComboBoxItem Content="Emeraude" Tag="#FF4ADE80"/>
          <ComboBoxItem Content="Rouge Rubis" Tag="#FFF87171"/>
          <ComboBoxItem Content="Violet" Tag="#FFC084FC"/>
        </ComboBox>

        <TextBlock Text="Couleur des yeux (repos)" Foreground="#FFE2E8F0" Margin="0,8,0,2"/>
        <ComboBox x:Name="CbEye" Background="#FF1E293B" Foreground="#FF0F172A">
          <ComboBoxItem Content="Ambre" Tag="#FBBF24"/>
          <ComboBoxItem Content="Cyan" Tag="#38BDF8"/>
          <ComboBoxItem Content="Emeraude" Tag="#4ADE80"/>
          <ComboBoxItem Content="Rubis" Tag="#F87171"/>
          <ComboBoxItem Content="Blanc" Tag="#F8FAFC"/>
        </ComboBox>

        <CheckBox x:Name="ChkIdle" Content="Animation au repos (respiration)" Foreground="#FFF1F5F9" Margin="0,8,0,3"/>
        <CheckBox x:Name="ChkBlink" Content="Clignement des yeux" Foreground="#FFF1F5F9" Margin="0,3"/>

        <TextBlock Text="COMMENTAIRES &amp; VOIX" FontSize="11" FontWeight="Bold" Foreground="#FF94A3B8" Margin="0,14,0,6"/>
        <CheckBox x:Name="ChkCompanion" Content="Commentaires autonomes actifs" Foreground="#FFF1F5F9" Margin="0,3"/>
        <CheckBox x:Name="ChkVoice" Content="Voix activee" Foreground="#FFF1F5F9" Margin="0,3"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Delai premier commentaire (s)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValFirstC" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlFirstC" Minimum="2" Maximum="30" SmallChange="1" LargeChange="2" TickFrequency="1" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Delai entre commentaires (s)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValComment" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlComment" Minimum="8" Maximum="120" SmallChange="1" LargeChange="5" TickFrequency="1" IsSnapToTickEnabled="True"/>

        <DockPanel Margin="0,8,0,2">
          <TextBlock Text="Duree des bulles spontanees (s)" Foreground="#FFE2E8F0"/>
          <TextBlock x:Name="ValBubbleDur" DockPanel.Dock="Right" HorizontalAlignment="Right" Foreground="#FFD4A843" FontWeight="Bold"/>
        </DockPanel>
        <Slider x:Name="SlBubbleDur" Minimum="3" Maximum="25" SmallChange="1" LargeChange="2" TickFrequency="1" IsSnapToTickEnabled="True"/>
      </StackPanel>
    </ScrollViewer>

    <Grid Grid.Row="2" Margin="0,12,0,0">
      <Grid.ColumnDefinitions>
        <ColumnDefinition Width="Auto"/>
        <ColumnDefinition Width="*"/>
        <ColumnDefinition Width="Auto"/>
        <ColumnDefinition Width="Auto"/>
      </Grid.ColumnDefinitions>
      <Button x:Name="BtnReset" Grid.Column="0" Content="Reinitialiser" Padding="10,6" Background="#FF1E293B" Foreground="#FFE2E8F0" BorderThickness="0" Cursor="Hand"/>
      <Button x:Name="BtnCancel" Grid.Column="2" Content="Annuler" Padding="12,6" Margin="0,0,8,0" Background="#FF1E293B" Foreground="#FFE2E8F0" BorderThickness="0" Cursor="Hand"/>
      <Button x:Name="BtnSave" Grid.Column="3" Content="Enregistrer" Padding="14,6" Background="#FFD4A843" Foreground="#FF0F172A" FontWeight="Bold" BorderThickness="0" Cursor="Hand"/>
    </Grid>
  </Grid>
</Window>
"@
    $sr = New-Object System.Xml.XmlNodeReader ([xml]$sx)
    $sw = [Windows.Markup.XamlReader]::Load($sr)

    $chkStatic    = $sw.FindName("ChkStatic")
    $chkTopmost   = $sw.FindName("ChkTopmost")
    $chkComplain  = $sw.FindName("ChkComplain")
    $chkDblFeed   = $sw.FindName("ChkDblFeed")
    $chkStartHome = $sw.FindName("ChkStartHome")
    $btnSetHome   = $sw.FindName("BtnSetHome")
    $chkIdle      = $sw.FindName("ChkIdle")
    $chkBlink     = $sw.FindName("ChkBlink")
    $chkCompanion = $sw.FindName("ChkCompanion")
    $chkVoice     = $sw.FindName("ChkVoice")
    $cbSkin       = $sw.FindName("CbSkin")
    $cbAccent     = $sw.FindName("CbAccent")
    $cbEye        = $sw.FindName("CbEye")

    $slWalk      = $sw.FindName("SlWalk");      $valWalk      = $sw.FindName("ValWalk")
    $slRoam      = $sw.FindName("SlRoam");      $valRoam      = $sw.FindName("ValRoam")
    $slRoamRad   = $sw.FindName("SlRoamRad");   $valRoamRad   = $sw.FindName("ValRoamRad")
    $slShake     = $sw.FindName("SlShake");     $valShake     = $sw.FindName("ValShake")
    $slScale     = $sw.FindName("SlScale");     $valScale     = $sw.FindName("ValScale")
    $slOpacity   = $sw.FindName("SlOpacity");   $valOpacity   = $sw.FindName("ValOpacity")
    $slBubbleW   = $sw.FindName("SlBubbleW");   $valBubbleW   = $sw.FindName("ValBubbleW")
    $slBubbleFS  = $sw.FindName("SlBubbleFS");  $valBubbleFS  = $sw.FindName("ValBubbleFS")
    $slFirstC    = $sw.FindName("SlFirstC");    $valFirstC    = $sw.FindName("ValFirstC")
    $slComment   = $sw.FindName("SlComment");   $valComment   = $sw.FindName("ValComment")
    $slBubbleDur = $sw.FindName("SlBubbleDur"); $valBubbleDur = $sw.FindName("ValBubbleDur")

    $slWalk.Tag      = @{ Txt = $valWalk;      Fmt = "{0:0.0} px" }
    $slRoam.Tag      = @{ Txt = $valRoam;      Fmt = "{0:0} s" }
    $slRoamRad.Tag   = @{ Txt = $valRoamRad;   Fmt = "{0:0} px" }
    $slShake.Tag     = @{ Txt = $valShake;     Fmt = "{0:0}" }
    $slScale.Tag     = @{ Txt = $valScale;     Fmt = "{0:0}%" ; Mul = 100 }
    $slOpacity.Tag   = @{ Txt = $valOpacity;   Fmt = "{0:0}%" ; Mul = 100 }
    $slBubbleW.Tag   = @{ Txt = $valBubbleW;   Fmt = "{0:0} px" }
    $slBubbleFS.Tag  = @{ Txt = $valBubbleFS;  Fmt = "{0:0.0} pt" }
    $slFirstC.Tag    = @{ Txt = $valFirstC;    Fmt = "{0:0} s" }
    $slComment.Tag   = @{ Txt = $valComment;   Fmt = "{0:0} s" }
    $slBubbleDur.Tag = @{ Txt = $valBubbleDur; Fmt = "{0:0} s" }

    foreach ($sl in @($slWalk, $slRoam, $slRoamRad, $slShake, $slScale, $slOpacity, $slBubbleW, $slBubbleFS, $slFirstC, $slComment, $slBubbleDur)) {
        $sl.Add_ValueChanged({
            param($sender, $e)
            $info = $sender.Tag
            $v = [double]$sender.Value
            if ($info.Mul) { $v = $v * [double]$info.Mul }
            $info.Txt.Text = [string]::Format($info.Fmt, $v)
        })
    }

    $selectTag = {
        param($cb, $tagVal)
        for ($i = 0; $i -lt $cb.Items.Count; $i++) {
            if ([string]$cb.Items[$i].Tag -eq [string]$tagVal) { $cb.SelectedIndex = $i; return }
        }
        if ($cb.Items.Count -gt 0) { $cb.SelectedIndex = 0 }
    }

    $fillUI = {
        param($c)
        $chkStatic.IsChecked    = [bool]$c.staticMode
        $chkTopmost.IsChecked   = [bool]$c.topmost
        $chkComplain.IsChecked  = [bool]$c.complainOn
        $chkDblFeed.IsChecked   = [bool]$c.doubleClickFeed
        $chkStartHome.IsChecked = [bool]$c.startAtHome
        $chkIdle.IsChecked      = [bool]$c.idleAnimOn
        $chkBlink.IsChecked     = [bool]$c.blinkOn
        $chkCompanion.IsChecked = [bool]$c.companionOn
        $chkVoice.IsChecked     = [bool]$c.voiceOn
        $slWalk.Value           = [double]$c.walkSpeed
        $slRoam.Value           = [double]$c.roamInterval
        $slRoamRad.Value        = [double]$c.roamRadius
        $slShake.Value          = [double]$c.shakeSensitivity
        $slScale.Value          = [double]$c.widgetScale
        $slOpacity.Value        = [double]$c.opacity
        $slBubbleW.Value        = [double]$c.bubbleWidth
        $slBubbleFS.Value       = [double]$c.bubbleFontSize
        $slFirstC.Value         = [double]$c.firstCommentDelay
        $slComment.Value        = [double]$c.commentDelay
        $slBubbleDur.Value      = [double]$c.bubbleDuration
        & $selectTag $cbSkin   $c.skin
        & $selectTag $cbAccent $c.bubbleAccent
        & $selectTag $cbEye    $c.eyeColor
    }
    & $fillUI $script:cfg

    $cbSkin.Add_SelectionChanged({
        if ($cbSkin.SelectedItem) {
            $sid = [string]$cbSkin.SelectedItem.Tag
            if ($script:skinDefs.ContainsKey($sid)) {
                $d = $script:skinDefs[$sid]
                & $selectTag $cbAccent $d.Accent
                & $selectTag $cbEye    $d.Eye
                $slOpacity.Value = [double]$d.Opacity
            }
        }
    })

    $btnSetHome.Add_Click({
        $script:cfg.homeLeft = [Math]::Round($win.Left, 0)
        $script:cfg.homeTop  = [Math]::Round($win.Top, 0)
        $chkStartHome.IsChecked = $true
        $btnSetHome.Content = "Position memorisee ($($script:cfg.homeLeft), $($script:cfg.homeTop))"
    })

    $sw.FindName("BtnReset").Add_Click({
        $def = @{
            skin = "classique"; staticMode = $false; walkSpeed = 5.5; roamInterval = 14; roamRadius = 240
            commentDelay = 17; firstCommentDelay = 3; bubbleDuration = 9; bubbleWidth = 280
            bubbleFontSize = 12.5; bubbleAccent = "#FFD4A843"; eyeColor = "#FBBF24"
            widgetScale = 1.0; opacity = 1.0; topmost = $true; voiceOn = $true
            companionOn = $true; complainOn = $true; shakeSensitivity = 3
            doubleClickFeed = $true; blinkOn = $true; idleAnimOn = $true; startAtHome = $false
        }
        & $fillUI $def
    })
    $sw.FindName("BtnCancel").Add_Click({ $sw.Close() })
    $sw.FindName("BtnSave").Add_Click({
        if ($cbSkin.SelectedItem) { $script:cfg.skin = [string]$cbSkin.SelectedItem.Tag }
        $script:cfg.staticMode        = [bool]$chkStatic.IsChecked
        $script:cfg.topmost           = [bool]$chkTopmost.IsChecked
        $script:cfg.complainOn        = [bool]$chkComplain.IsChecked
        $script:cfg.doubleClickFeed   = [bool]$chkDblFeed.IsChecked
        $script:cfg.startAtHome       = [bool]$chkStartHome.IsChecked
        $script:cfg.idleAnimOn        = [bool]$chkIdle.IsChecked
        $script:cfg.blinkOn           = [bool]$chkBlink.IsChecked
        $script:cfg.companionOn       = [bool]$chkCompanion.IsChecked
        $script:cfg.voiceOn           = [bool]$chkVoice.IsChecked
        $script:cfg.walkSpeed         = [Math]::Round([double]$slWalk.Value, 1)
        $script:cfg.roamInterval      = [int]$slRoam.Value
        $script:cfg.roamRadius        = [int]$slRoamRad.Value
        $script:cfg.shakeSensitivity  = [int]$slShake.Value
        $script:cfg.widgetScale       = [Math]::Round([double]$slScale.Value, 2)
        $script:cfg.opacity           = [Math]::Round([double]$slOpacity.Value, 2)
        $script:cfg.bubbleWidth       = [int]$slBubbleW.Value
        $script:cfg.bubbleFontSize    = [Math]::Round([double]$slBubbleFS.Value, 1)
        $script:cfg.firstCommentDelay = [int]$slFirstC.Value
        $script:cfg.commentDelay      = [int]$slComment.Value
        $script:cfg.bubbleDuration    = [int]$slBubbleDur.Value
        if ($cbAccent.SelectedItem) { $script:cfg.bubbleAccent = [string]$cbAccent.SelectedItem.Tag }
        if ($cbEye.SelectedItem)    { $script:cfg.eyeColor     = [string]$cbEye.SelectedItem.Tag }
        Apply-WidgetConfig
        Save-WidgetConfig
        $sw.Close()
        Show-Bubble "Parametres enregistres." 3
    })

    $sw.ShowDialog() | Out-Null
}

$mSkinMenu = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Skin / Personnalite" }
foreach ($sk in @("classique", "cyber", "ombre", "solaire", "momie")) {
    $mi = New-Object System.Windows.Controls.MenuItem -Property @{ Header = $script:skinDefs[$sk].Name; Tag = $sk }
    $mi.Add_Click({
        param($sender, $e)
        $sid = [string]$sender.Tag
        $script:cfg.skin = $sid
        Apply-Skin $sid $true
        Apply-WidgetConfig
        Save-WidgetConfig
        Show-Bubble "Skin active : $($script:skinDefs[$sid].Name)" 3
    })
    [void]$mSkinMenu.Items.Add($mi)
}
$mSettings = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Parametres du widget..." }
$mSettings.Add_Click({ Open-WidgetSettings })
$mQuit = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Fermer le widget" }
$mQuit.Add_Click({ $win.Close() })
[void]$ctx.Items.Add($mFeed)
[void]$ctx.Items.Add($mComment)
[void]$ctx.Items.Add($mAsk)
[void]$ctx.Items.Add($mVoice)
[void]$ctx.Items.Add($mComp)
[void]$ctx.Items.Add($mNet)
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
[void]$ctx.Items.Add($mSkinMenu)
[void]$ctx.Items.Add($mExclSet)
[void]$ctx.Items.Add($mExclClear)
[void]$ctx.Items.Add((New-Object System.Windows.Controls.Separator))
[void]$ctx.Items.Add($mSettings)
[void]$ctx.Items.Add($mQuit)
$spriteHost.ContextMenu = $ctx

# Animation articulee legere (faible empreinte CPU/GPU)
$animTimer = New-Object System.Windows.Threading.DispatcherTimer
$animTimer.Interval = [TimeSpan]::FromMilliseconds(220)
$animTimer.Add_Tick({
    $isWalking = ($script:targetLeft -ne $null -and -not $script:dragging -and $promptBox.Visibility -ne [System.Windows.Visibility]::Visible)
    if ($isWalking -or $script:speaking) {
        if ($animTimer.Interval.TotalMilliseconds -gt 130) { $animTimer.Interval = [TimeSpan]::FromMilliseconds(95) }
        $script:animPhase += 0.34
    } else {
        if ($animTimer.Interval.TotalMilliseconds -lt 300) { $animTimer.Interval = [TimeSpan]::FromMilliseconds(360) }
        $script:animPhase += 0.28
    }

    if ($isWalking) {
        $dx = $script:targetLeft - $win.Left
        $dy = $script:targetTop  - $win.Top
        $dist = [Math]::Sqrt($dx*$dx + $dy*$dy)
        if ($dist -lt 5.0) {
            $script:targetLeft = $null
            $script:targetTop  = $null
            $isWalking = $false
        } else {
            $step = [Math]::Max(1.0, [double]$script:cfg.walkSpeed * [double]$script:skinMeta.WalkMul)
            $nextL = $win.Left + ($dx / $dist) * $step
            $nextT = $win.Top  + ($dy / $dist) * $step
            if (Test-InExclusionZone $nextL $nextT) {
                $script:targetLeft = $null
                $script:targetTop  = $null
                $isWalking = $false
            } else {
                $win.Left = $nextL
                $win.Top  = $nextT
                if ($dx -lt -1) { $spriteFlip.ScaleX = -1 } elseif ($dx -gt 1) { $spriteFlip.ScaleX = 1 }
                $swing = [Math]::Sin($script:animPhase * 1.4)
                $st = [string]$script:skinMeta.Stride
                if ($st -eq "float") {
                    $legLeftRot.Angle  =  6.0
                    $legRightRot.Angle = -6.0
                    $armFrontRot.Angle = -10.0 + $swing * 6.0
                    $armBackRot.Angle  =  10.0 - $swing * 6.0
                    $headRot.Angle     =  $swing * 2.0
                    $headBob.Y         =  0
                    $spriteBounce.Y    = -6.0 + [Math]::Sin($script:animPhase * 0.9) * 5.0
                } elseif ($st -eq "limp") {
                    $legLeftRot.Angle  =  $swing * 28.0
                    $legRightRot.Angle = -$swing * 8.0
                    $armFrontRot.Angle =  14.0 + $swing * 22.0
                    $armBackRot.Angle  = -$swing * 12.0
                    $headRot.Angle     =  $swing * 6.0
                    $headBob.Y         = -[Math]::Abs($swing) * 2.5
                    $spriteBounce.Y    = -[Math]::Abs([Math]::Sin($script:animPhase * 0.7)) * 5.0
                } elseif ($st -eq "brisk") {
                    $legLeftRot.Angle  =  $swing * 28.0
                    $legRightRot.Angle = -$swing * 28.0
                    $armFrontRot.Angle =  $swing * 24.0
                    $armBackRot.Angle  = -$swing * 24.0
                    $headRot.Angle     =  $swing * 4.5
                    $headBob.Y         = -[Math]::Abs($swing) * 2.2
                    $spriteBounce.Y    = -[Math]::Abs($swing) * 5.5
                } else {
                    $legLeftRot.Angle  =  $swing * 22.0
                    $legRightRot.Angle = -$swing * 22.0
                    $armFrontRot.Angle =  $swing * 18.0
                    $armBackRot.Angle  = -$swing * 18.0
                    $headRot.Angle     =  $swing * 3.0
                    $headBob.Y         = -[Math]::Abs($swing) * 1.8
                    $spriteBounce.Y    = -[Math]::Abs($swing) * 4.0
                }
            }
        }
    }
    if (-not $isWalking) {
        $legLeftRot.Angle  = 0
        $legRightRot.Angle = 0
        if ($script:speaking) {
            $t = $script:animPhase * 1.8
            $jawOffset.Y       = if ([Math]::Sin($t) -gt 0) { 2.8 } else { 0.0 }
            $headRot.Angle     = [Math]::Sin($t * 0.45) * 4.5
            $headBob.Y         = [Math]::Sin($t * 0.7) * 1.5
            $armFrontRot.Angle = -14.0 + [Math]::Sin($t * 0.6) * 12.0
            $armBackRot.Angle  = 6.0 + [Math]::Cos($t * 0.5) * 6.0
            $spriteBounce.Y    = -[Math]::Abs([Math]::Sin($t * 0.4)) * 2.5
        } else {
            $jawOffset.Y = 0
            if ($script:cfg.idleAnimOn) {
                $idle = [Math]::Sin($script:animPhase * 0.55)
                $headRot.Angle     = $idle * 2.0
                $headBob.Y         = $idle * 1.2
                $armFrontRot.Angle = $idle * 4.0
                $armBackRot.Angle  = -$idle * 4.0
                $spriteBounce.Y    = $idle * 1.5
            } else {
                $headRot.Angle     = 0
                $headBob.Y         = 0
                $armFrontRot.Angle = 0
                $armBackRot.Angle  = 0
                $spriteBounce.Y    = 0
            }
        }
    }
    if ($script:cfg.blinkOn -and $script:rng.Next(0, 35) -eq 1) {
        $eye.Height = 1.5
    } elseif ($eye.Height -lt 4.6) {
        $eye.Height = 4.6
    }
})
$animTimer.Start()

# Verification des demandes d'autorisation Agent (quand Anubis veut agir sur le PC)
$script:askingApproval = $false
$script:seenApprovals = @{}
$approvalTimer = New-Object System.Windows.Threading.DispatcherTimer
$approvalTimer.Interval = [TimeSpan]::FromMilliseconds(350)
$approvalTimer.Add_Tick({
    if (-not $script:busy -or $script:askingApproval) { return }
    $script:askingApproval = $true
    $code = @'
param($BaseUrl)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(4)
$raw = $http.GetStringAsync("$BaseUrl/v1/agent/pending").GetAwaiter().GetResult()
$http.Dispose()
return $raw
'@
    Start-BgTask $code @{ BaseUrl = $BaseUrl } {
        param($res, $err)
        if ($res -and $res.Count -gt 0 -and -not [string]::IsNullOrWhiteSpace([string]$res[0])) {
            try {
                $d = ([string]$res[0]) | ConvertFrom-Json
                foreach ($item in $d.pending) {
                    if ($script:seenApprovals.ContainsKey($item.id)) { continue }
                    $script:seenApprovals[$item.id] = $true
                    $msg = "Anubis demande ton autorisation :`n`n$($item.summary)`n`nAutoriser cette action ?"
                    $ans = [System.Windows.MessageBox]::Show($win, $msg, "Anubis - Autorisation requise", [System.Windows.MessageBoxButton]::YesNo, [System.Windows.MessageBoxImage]::Question)
                    $allow = ($ans -eq [System.Windows.MessageBoxResult]::Yes)
                    $postCode = @'
param($BaseUrl, $Id, $Allow)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$payload = @{ id = $Id; allow = $Allow } | ConvertTo-Json -Compress
$content = New-Object System.Net.Http.StringContent($payload, [System.Text.Encoding]::UTF8, "application/json")
$null = $http.PostAsync("$BaseUrl/v1/agent/approve", $content).GetAwaiter().GetResult()
$http.Dispose()
'@
                    Start-BgTask $postCode @{ BaseUrl = $BaseUrl; Id = [string]$item.id; Allow = $allow } $null
                }
            } catch {}
        }
        $script:askingApproval = $false
    }
})
$approvalTimer.Start()

# Patrouille autonome sur le bureau
$roamTimer = New-Object System.Windows.Threading.DispatcherTimer
$roamTimer.Interval = [TimeSpan]::FromSeconds(8)
$roamTimer.Add_Tick({
    $baseRoam = [Math]::Max(5, [int]([double]$script:cfg.roamInterval * [double]$script:skinMeta.RoamMul))
    $minR = [Math]::Max(4, [int]($baseRoam * 0.7))
    $maxR = [Math]::Max($minR + 2, [int]($baseRoam * 1.35))
    $roamTimer.Interval = [TimeSpan]::FromSeconds($script:rng.Next($minR, $maxR))
    if ($script:cfg.staticMode) {
        $script:targetLeft = $null
        $script:targetTop  = $null
        return
    }
    if ($script:dragging -or $promptBox.Visibility -eq [System.Windows.Visibility]::Visible) { return }
    $wa = [System.Windows.SystemParameters]::WorkArea
    $maxX = [Math]::Max($wa.Left + 20, $wa.Right - 220)
    $maxY = [Math]::Max($wa.Top + 40, $wa.Bottom - 200)
    $rad = [Math]::Max(80, [int]$script:cfg.roamRadius)
    $radY = [Math]::Max(50, [int]($rad / 2))
    for ($try = 0; $try -lt 12; $try++) {
        $nx = $win.Left + $script:rng.Next(-$rad, $rad + 1)
        $ny = $win.Top  + $script:rng.Next(-$radY, $radY + 1)
        $tx = [Math]::Min($maxX, [Math]::Max($wa.Left + 20, $nx))
        $ty = [Math]::Min($maxY, [Math]::Max($wa.Top + 40, $ny))
        $midX = ($win.Left + $tx) / 2.0
        $midY = ($win.Top + $ty) / 2.0
        if (-not (Test-InExclusionZone $tx $ty) -and -not (Test-InExclusionZone $midX $midY)) {
            $script:targetLeft = $tx
            $script:targetTop  = $ty
            break
        }
    }
})
$roamTimer.Start()

# Premier commentaire spontane au demarrage
$firstTimer = New-Object System.Windows.Threading.DispatcherTimer
$firstTimer.Interval = [TimeSpan]::FromSeconds([Math]::Max(2, [int]$script:cfg.firstCommentDelay))
$firstTimer.Add_Tick({
    $firstTimer.Stop()
    Invoke-CompanionTick $false
})
$firstTimer.Start()

$loopTimer = New-Object System.Windows.Threading.DispatcherTimer
$loopTimer.Interval = [TimeSpan]::FromSeconds(12)
$loopTimer.Add_Tick({
    $baseC = [Math]::Max(8, [int]([double]$script:cfg.commentDelay * [double]$script:skinMeta.CommentMul))
    $minC = [Math]::Max(6, [int]($baseC * 0.75))
    $maxC = [Math]::Max($minC + 2, [int]($baseC * 1.25))
    $loopTimer.Interval = [TimeSpan]::FromSeconds($script:rng.Next($minC, $maxC))
    Invoke-CompanionTick $false
})
$loopTimer.Start()

$win.Add_Closed({
    $animTimer.Stop()
    $dragWatchTimer.Stop()
    $approvalTimer.Stop()
    $roamTimer.Stop()
    $firstTimer.Stop()
    $loopTimer.Stop()
    $pool.Close()
    $pool.Dispose()
})

$win.ShowDialog() | Out-Null
