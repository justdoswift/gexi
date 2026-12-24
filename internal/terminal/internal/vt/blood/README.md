# Blood VT shim

`internal/terminal/internal/vt` binds a small Blood cdylib (`vtshim`) through purego instead
of libghostty-vt. Its exports are the `bv_*` functions in `vtshim/main.blood`;
`blood.patch` carries the matching `pkg/vt` and `workspace.blood` changes
(row-level prompt metadata, wrap clearing, and shim workspace registration).

Build and install the library into mygo's native cache:

```sh
BLOOD=/path/to/blood BLOOD_SRC=/tmp/blood-src \
  internal/terminal/internal/vt/blood/build.sh
```

The script applies `blood.patch` (Blood base commit `37e4954`), copies the shim into
`bench/vtshim`, builds the release cdylib and installs it under
`~/Library/Caches/mygo/natives/<sha256>/libvtshim.dylib` matching
`internal/terminal/mygo-plugin.json`. `scripts/deploy-local.sh` and the tests then find
it automatically.
