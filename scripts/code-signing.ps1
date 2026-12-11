function Assert-GeneralStoreCodeSignature {
    param([string]$Path, [string]$Thumbprint)

    $signature = Get-AuthenticodeSignature -LiteralPath $Path
    if ($signature.Status -ne 'Valid' -or $signature.SignatureType -ne 'Authenticode' -or
        $signature.SignerCertificate.Thumbprint -ne ($Thumbprint -replace '\s', '')) {
        throw "Authenticode signature does not match the configured certificate: $Path ($($signature.Status))"
    }
}

function Invoke-GeneralStoreCodeSigning {
    param([string[]]$Paths, [string]$Thumbprint, [string]$TimestampUrl)

    $signtool = (Get-Command signtool.exe -ErrorAction SilentlyContinue).Source
    if (-not $signtool) {
        $kits = Join-Path ${env:ProgramFiles(x86)} 'Windows Kits\10\bin'
        $signtool = Get-ChildItem -Path $kits -Filter signtool.exe -Recurse -ErrorAction SilentlyContinue |
            Where-Object { $_.FullName -match '\\x64\\' } |
            Sort-Object FullName -Descending |
            Select-Object -First 1 -ExpandProperty FullName
    }
    if (-not $signtool) { throw 'signtool.exe not found; install the Windows SDK for code signing' }

    $certificate = $Thumbprint -replace '\s', ''
    foreach ($path in $Paths) {
        & $signtool sign /sha1 $certificate /fd SHA256 /tr $TimestampUrl /td SHA256 $path
        if ($LASTEXITCODE -ne 0) { throw "Authenticode signing failed: $path" }
        Assert-GeneralStoreCodeSignature -Path $path -Thumbprint $certificate
    }
}
