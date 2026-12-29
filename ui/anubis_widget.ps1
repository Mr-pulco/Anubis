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

    <!-- Personnage Anubis Pixel-Art 48x60 (sans cadre, anime et orientable) -->
    <Grid x:Name="SpriteHost" HorizontalAlignment="Center" Cursor="Hand" RenderTransformOrigin="0.5,0.5">
      <Grid.RenderTransform>
        <TransformGroup>
          <ScaleTransform x:Name="SpriteFlip" ScaleX="1" ScaleY="1"/>
          <TranslateTransform x:Name="SpriteBounce" X="0" Y="0"/>
        </TransformGroup>
      </Grid.RenderTransform>
      <Grid.Effect>
        <DropShadowEffect BlurRadius="14" ShadowDepth="4" Opacity="0.7" Color="#000000"/>
      </Grid.Effect>
      <Canvas x:Name="AnubisCanvas" Width="110" Height="138" SnapsToDevicePixels="True"
              RenderOptions.EdgeMode="Aliased" Background="#01000000">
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
        <!-- Collier Ousekh -->
        <Rectangle Canvas.Left="34.5" Canvas.Top="50.6" Width="34.5" Height="9.2" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="36.8" Canvas.Top="57.5" Width="29.9" Height="2.3" Fill="#FFB45309"/>
        <Rectangle Canvas.Left="41.4" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FF38BDF8"/>
        <Rectangle Canvas.Left="50.6" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FFEF4444"/>
        <Rectangle Canvas.Left="59.8" Canvas.Top="52.9" Width="4.6" Height="4.6" Fill="#FF38BDF8"/>
        <!-- Torse -->
        <Rectangle Canvas.Left="36.8" Canvas.Top="59.8" Width="29.9" Height="25.3" Fill="#FF52607A"/>
        <Rectangle Canvas.Left="39.1" Canvas.Top="59.8" Width="25.3" Height="23.0" Fill="#FF2D3648"/>
        <Rectangle Canvas.Left="43.7" Canvas.Top="62.1" Width="16.1" Height="6.9" Fill="#FF3B475E"/>
        <!-- Bras arriere + Croix Ankh -->
        <Rectangle Canvas.Left="27.6" Canvas.Top="59.8" Width="9.2" Height="23.0" Fill="#FF52607A"/>
        <Rectangle Canvas.Left="29.9" Canvas.Top="62.1" Width="6.9" Height="18.4" Fill="#FF2D3648"/>
        <Rectangle Canvas.Left="29.9" Canvas.Top="75.9" Width="6.9" Height="4.6" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="18.4" Canvas.Top="78.2" Width="9.2" Height="6.9" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="20.7" Canvas.Top="80.5" Width="4.6" Height="2.3" Fill="#FF1E293B"/>
        <Rectangle Canvas.Left="20.7" Canvas.Top="85.1" Width="4.6" Height="11.5" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="16.1" Canvas.Top="87.4" Width="13.8" Height="2.3" Fill="#FFEAB308"/>
        <!-- Bras avant -->
        <Rectangle Canvas.Left="66.7" Canvas.Top="59.8" Width="9.2" Height="23.0" Fill="#FF52607A"/>
        <Rectangle Canvas.Left="66.7" Canvas.Top="62.1" Width="6.9" Height="18.4" Fill="#FF364156"/>
        <Rectangle Canvas.Left="66.7" Canvas.Top="75.9" Width="6.9" Height="4.6" Fill="#FFEAB308"/>
        <!-- Pagne Chendjyt -->
        <Rectangle Canvas.Left="36.8" Canvas.Top="82.8" Width="29.9" Height="6.9" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="48.3" Canvas.Top="82.8" Width="6.9" Height="6.9" Fill="#FF38BDF8"/>
        <Rectangle Canvas.Left="36.8" Canvas.Top="89.7" Width="29.9" Height="18.4" Fill="#FF94A3B8"/>
        <Rectangle Canvas.Left="39.1" Canvas.Top="89.7" Width="25.3" Height="16.1" Fill="#FFF1F5F9"/>
        <Rectangle Canvas.Left="48.3" Canvas.Top="89.7" Width="9.2" Height="20.7" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="50.6" Canvas.Top="92.0" Width="4.6" Height="13.8" Fill="#FF1D4ED8"/>
        <!-- Jambes & sandales -->
        <Rectangle x:Name="LegLeft" Canvas.Left="39.1" Canvas.Top="108.1" Width="9.2" Height="20.7" Fill="#FF52607A"/>
        <Rectangle Canvas.Left="41.4" Canvas.Top="108.1" Width="6.9" Height="18.4" Fill="#FF2D3648"/>
        <Rectangle x:Name="LegRight" Canvas.Left="55.2" Canvas.Top="108.1" Width="9.2" Height="20.7" Fill="#FF52607A"/>
        <Rectangle Canvas.Left="57.5" Canvas.Top="108.1" Width="6.9" Height="18.4" Fill="#FF364156"/>
        <Rectangle Canvas.Left="36.8" Canvas.Top="126.5" Width="13.8" Height="4.6" Fill="#FFEAB308"/>
        <Rectangle Canvas.Left="55.2" Canvas.Top="126.5" Width="13.8" Height="4.6" Fill="#FFEAB308"/>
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
$jawOffset    = $win.FindName("JawOffset")
$eye          = $win.FindName("AnubisEye")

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
    $watch.Add_Tick({
        if ($iar.IsCompleted) {
            $watch.Stop()
            $res = $null
            try { $res = $ps.EndInvoke($iar) } catch {}
            $ps.Dispose()
            if ($onDone -ne $null) { & $onDone $res }
        }
    })
    $watch.Start()
}

function Set-EyeColor([string]$hex) {
    $brush = (New-Object System.Windows.Media.BrushConverter).ConvertFromString($hex)
    $eye.Fill = $brush
}

$hideTimer = New-Object System.Windows.Threading.DispatcherTimer
$hideTimer.Interval = [TimeSpan]::FromSeconds(8)
$hideTimer.Add_Tick({
    $hideTimer.Stop()
    $bubble.Visibility = [System.Windows.Visibility]::Collapsed
})

function Show-Bubble([string]$text, [int]$secs = 8) {
    if ([string]::IsNullOrWhiteSpace($text)) { return }
    $bubbleText.Text = $text
    $bubble.Visibility = [System.Windows.Visibility]::Visible
    $hideTimer.Stop()
    $hideTimer.Interval = [TimeSpan]::FromSeconds($secs)
    $hideTimer.Start()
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
$payload = @{ text = $CleanText; voice = "st_M3"; rate = "+0%"; pitch = "+0Hz" } | ConvertTo-Json -Compress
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
        param($r)
        $script:speaking = $false
        $jawOffset.Y = 0
        Set-EyeColor "#FBBF24"
    }
}

function Invoke-CompanionTick([bool]$force) {
    if ($script:busy) { return }
    if (-not $force -and -not $script:companionOn) { return }
    $script:busy = $true
    if ($force) { Set-EyeColor "#38BDF8" }
    $url = "$BaseUrl/v1/companion/tick"
    if ($force) { $url += "?force=1" }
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
        param($res)
        $script:busy = $false
        Set-EyeColor "#FBBF24"
        if ($res -and $res.Count -gt 0 -and -not [string]::IsNullOrWhiteSpace([string]$res[0])) {
            try {
                $data = ([string]$res[0]) | ConvertFrom-Json
                if ($data.speak -and $data.text) {
                    $txt = [string]$data.text
                    Show-Bubble $txt 9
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
    Show-Bubble "..." 20
    $code = @'
param($BaseUrl, $Question)
Add-Type -AssemblyName System.Net.Http
$http = New-Object System.Net.Http.HttpClient
$http.Timeout = [TimeSpan]::FromSeconds(45)
$body = @{
    model = "anubis"
    stream = $false
    preset = "anubis_voice"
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
}
$http.Dispose()
return $out
'@
    Start-BgTask $code @{ BaseUrl = $BaseUrl; Question = $q } {
        param($res)
        $script:busy = $false
        Set-EyeColor "#FBBF24"
        if ($res -and $res.Count -gt 0 -and -not [string]::IsNullOrWhiteSpace([string]$res[0])) {
            $ans = [string]$res[0]
            Show-Bubble $ans 12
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

# Drag fluide vs clic simple (mesure sur position fenetre)
$spriteHost.Add_MouseLeftButtonDown({
    param($s, $e)
    $script:dragging = $true
    $script:targetLeft = $null
    $script:targetTop = $null
    $oldL = $win.Left
    $oldT = $win.Top
    try { $win.DragMove() } catch {}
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

# Menu contextuel clic droit
$ctx = New-Object System.Windows.Controls.ContextMenu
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
$mQuit = New-Object System.Windows.Controls.MenuItem -Property @{ Header = "Fermer le widget" }
$mQuit.Add_Click({ $win.Close() })
[void]$ctx.Items.Add($mComment)
[void]$ctx.Items.Add($mAsk)
[void]$ctx.Items.Add($mVoice)
[void]$ctx.Items.Add($mComp)
[void]$ctx.Items.Add($mQuit)
$spriteHost.ContextMenu = $ctx

# Animation vivante (respiration, marche autonome sur le bureau, clignement, machoire)
$animTimer = New-Object System.Windows.Threading.DispatcherTimer
$animTimer.Interval = [TimeSpan]::FromMilliseconds(45)
$animTimer.Add_Tick({
    $script:animPhase += 0.14
    if ($script:speaking) {
        $jawOffset.Y = if ([Math]::Sin($script:animPhase * 2.8) -gt 0) { 2.5 } else { 0.0 }
        $spriteBounce.Y = - [Math]::Abs([Math]::Sin($script:animPhase * 1.4)) * 3.0
    } elseif ($script:targetLeft -ne $null -and -not $script:dragging -and $promptBox.Visibility -ne [System.Windows.Visibility]::Visible) {
        $dx = $script:targetLeft - $win.Left
        $dy = $script:targetTop  - $win.Top
        $dist = [Math]::Sqrt($dx*$dx + $dy*$dy)
        if ($dist -lt 4.0) {
            $script:targetLeft = $null
            $script:targetTop = $null
            $spriteBounce.Y = 0
        } else {
            $step = 2.6
            $win.Left += ($dx / $dist) * $step
            $win.Top  += ($dy / $dist) * $step
            if ($dx -lt -1) { $spriteFlip.ScaleX = -1 } elseif ($dx -gt 1) { $spriteFlip.ScaleX = 1 }
            $spriteBounce.Y = - [Math]::Abs([Math]::Sin($script:animPhase * 1.8)) * 4.5
        }
    } else {
        $spriteBounce.Y = [Math]::Sin($script:animPhase * 0.45) * 2.2
    }
    # Clignement d'oeil occasionnel
    if ($script:rng.Next(0, 140) -eq 1) {
        $eye.Height = 1.5
    } elseif ($eye.Height -lt 4.6) {
        $eye.Height = 4.6
    }
})
$animTimer.Start()

# Patrouille autonome sur le bureau toutes les 10-22 secondes
$roamTimer = New-Object System.Windows.Threading.DispatcherTimer
$roamTimer.Interval = [TimeSpan]::FromSeconds(12)
$roamTimer.Add_Tick({
    $roamTimer.Interval = [TimeSpan]::FromSeconds($script:rng.Next(10, 22))
    if ($script:dragging -or $promptBox.Visibility -eq [System.Windows.Visibility]::Visible) { return }
    $wa = [System.Windows.SystemParameters]::WorkArea
    $nx = $win.Left + $script:rng.Next(-220, 221)
    $ny = $win.Top  + $script:rng.Next(-110, 111)
    $maxX = [Math]::Max($wa.Left + 20, $wa.Right - 220)
    $maxY = [Math]::Max($wa.Top + 40, $wa.Bottom - 200)
    $script:targetLeft = [Math]::Min($maxX, [Math]::Max($wa.Left + 20, $nx))
    $script:targetTop  = [Math]::Min($maxY, [Math]::Max($wa.Top + 40, $ny))
})
$roamTimer.Start()

# Boucle compagnon rapide et variable (5-11s client, cadence <35s serveur)
$loopTimer = New-Object System.Windows.Threading.DispatcherTimer
$loopTimer.Interval = [TimeSpan]::FromSeconds(6)
$loopTimer.Add_Tick({
    $loopTimer.Interval = [TimeSpan]::FromSeconds($script:rng.Next(5, 11))
    Invoke-CompanionTick $false
})
$loopTimer.Start()

$win.Add_Closed({
    $animTimer.Stop()
    $roamTimer.Stop()
    $loopTimer.Stop()
    $pool.Close()
    $pool.Dispose()
})

$win.ShowDialog() | Out-Null
