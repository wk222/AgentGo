$ErrorActionPreference = 'Stop'

function Emit($o) { [Console]::Out.WriteLine(($o | ConvertTo-Json -Compress)); [Console]::Out.Flush() }

$app = $null
$pres = $null
try {
  $src = $env:OFFICEDOC_SRC
  $out = $env:OFFICEDOC_OUT
  $width = [int]$env:OFFICEDOC_WIDTH
  $want = @()
  if ($env:OFFICEDOC_SLIDES) { $want = @($env:OFFICEDOC_SLIDES.Split(',') | ForEach-Object { [int]$_ }) }

  $names = 'wpp', 'POWERPNT'
  $before = @(Get-Process -Name $names -ErrorAction SilentlyContinue | ForEach-Object { $_.Id })
  $lastErr = ''
  foreach ($id in $env:OFFICEDOC_PROGIDS.Split(',')) {
    try { $app = New-Object -ComObject $id; break } catch { $lastErr = $_.Exception.Message }
  }
  if (-not $app) { Emit @{ event = 'error'; kind = 'unavailable'; message = $lastErr }; exit 3 }

  $mine = @(Get-Process -Name $names -ErrorAction SilentlyContinue | Where-Object { $before -notcontains $_.Id } | ForEach-Object { $_.Id })
  Emit @{ event = 'started'; pids = ($mine -join ','); program = ('{0} {1}' -f $app.Name, $app.Version) }

  try { $app.DisplayAlerts = 1 } catch { }
  $pres = $app.Presentations.Open($src, -1, 0, 0)
  $count = [int]$pres.Slides.Count
  $h = [int][math]::Round($width * $pres.PageSetup.SlideHeight / $pres.PageSetup.SlideWidth)
  if ($want.Count -eq 0) { $want = @(1..$count) }
  foreach ($i in $want) {
    if ($i -lt 1 -or $i -gt $count) { continue }
    $pres.Slides.Item($i).Export((Join-Path $out ('slide-{0:000}.png' -f $i)), 'PNG', $width, $h)
  }
  Emit @{ event = 'done'; slides = $count }
} catch {
  Emit @{ event = 'error'; kind = 'failed'; message = $_.Exception.Message }
  exit 4
} finally {
  if ($pres) { try { $pres.Close() } catch { } }
  if ($app) {
    try { $app.Quit() } catch { }
    try { [void][Runtime.InteropServices.Marshal]::ReleaseComObject($app) } catch { }
  }
}
