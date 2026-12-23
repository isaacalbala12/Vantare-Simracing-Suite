# Picos de procesador del Relative en una máquina con gráfica real (NUNCA en el
# servidor: abre su ventana). Mide cada segundo dos vueltas de la demostración y
# apunta en qué segundo de la demo cae cada muestra, para cruzar los picos con
# lo que pasa (tráfico y destellos: 8-12 s, 28-36 s y 40-44 s).
# Uso: pwsh -File medir-picos.ps1 -Exe <vantare-relativo.exe> [-Salida picos.csv]
param([Parameter(Mandatory)][string]$Exe, [string]$Salida = 'picos.csv', [int]$Segundos = 100)
if ($env:VANTARE_SIN_GRAFICOS) { throw 'VANTARE_SIN_GRAFICOS está activo: aquí no se mide.' }
$p = Start-Process $Exe -ArgumentList '--demo' -WindowStyle Hidden -PassThru
try {
    $reloj = [Diagnostics.Stopwatch]::StartNew()
    $antes = $p.TotalProcessorTime.TotalMilliseconds; $marca = 0.0
    $muestras = while ($reloj.Elapsed.TotalSeconds -lt $Segundos -and -not $p.HasExited) {
        Start-Sleep -Milliseconds 1000
        $p.Refresh()
        $cpu = $p.TotalProcessorTime.TotalMilliseconds; $ahora = $reloj.Elapsed.TotalMilliseconds
        [pscustomobject]@{
            segundo = [math]::Round($ahora / 1000, 1)
            segundo_demo = [math]::Round(($ahora / 1000) % 50, 1)
            cpu_de_un_nucleo = [math]::Round(($cpu - $antes) / ($ahora - $marca) * 100, 2)
            privada_mb = [math]::Round($p.PrivateMemorySize64 / 1MB, 1)
        }
        $antes = $cpu; $marca = $ahora
    }
    $muestras | Export-Csv -NoTypeInformation -Encoding utf8 $Salida
    $regimen = @($muestras | Where-Object segundo -gt 5 | ForEach-Object cpu_de_un_nucleo | Sort-Object)
    'media {0:n2} %  p95 {1:n2} %  máximo {2:n2} %  ({3} muestras, sin el arranque)' -f `
        ($regimen | Measure-Object -Average).Average, $regimen[[int](0.95 * ($regimen.Count - 1))], $regimen[-1], $regimen.Count
} finally {
    if (-not $p.HasExited) { Stop-Process -Id $p.Id }
}
