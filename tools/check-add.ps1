# Build the first three instructions and run them in GNU's reference simulator.
$ErrorActionPreference = 'Stop'
$oldHome = $env:HOME
Push-Location (Join-Path $PSScriptRoot '..')
try {
    if (!$env:HOME) { $env:HOME = $env:USERPROFILE }
    New-Item -ItemType Directory -Force -Path build | Out-Null
    riscv64-unknown-elf-gcc -march=rv64gc -mabi=lp64d -nostdlib '-Wl,-Ttext=0x80000000' testdata/add.s -o build/add.elf
    if ($LASTEXITCODE) { throw 'Build failed' }

    riscv64-unknown-elf-objdump -d -M no-aliases,numeric build/add.elf
    if ($LASTEXITCODE) { throw 'Disassembly failed' }
    riscv64-unknown-elf-objcopy -O binary -j .text build/add.elf build/add.bin
    if ($LASTEXITCODE) { throw 'Binary extraction failed' }

    $bytes = [System.IO.File]::ReadAllBytes((Resolve-Path build/add.bin).Path)
    if ([BitConverter]::ToString($bytes) -ne '93-00-A0-00-13-01-40-01-B3-81-20-00') {
        throw 'Unexpected machine code in build/add.bin'
    }

    # Stop before fetching a fourth instruction.
    riscv64-unknown-elf-gdb -q -nx -batch build/add.elf `
        -ex 'target sim --memory-region=0x80000000,0x10000' `
        -ex 'set confirm off' -ex load -ex 'break *0x8000000c' -ex run `
        -ex 'info registers x1 x2 x3 pc' -ex 'p/d $x3' `
        -ex 'quit ($x1 != 10 || $x2 != 20 || $x3 != 30 || $pc != 0x8000000c)'
    if ($LASTEXITCODE) { throw 'Unexpected register values or GDB failure' }
} finally {
    $env:HOME = $oldHome
    Pop-Location
}
