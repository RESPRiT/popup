# popup

Renders one interactive pop-up in the terminal, prints the answer, and exits.

```sh
go install .
```

```sh
popup --title Backup \
  --banner '⚠  Disk almost full' --banner-style 'bold yellow' \
  --body '[Open the dashboard](https://example.com/disks)   Cmd+click' \
  --footer 'Press any key to dismiss'
```

```
╭─ Backup ───────────────────────╮
│ ⚠  Disk almost full            │
│                                │
│ Open the dashboard   Cmd+click │
│                                │
│ Press any key to dismiss       │
╰────────────────────────────────╯
```

With inputs, the answers go to stdout, one line each, in order. The pop-up is
drawn on `/dev/tty`, so capturing works:

```sh
if env=$(popup --choice 'Deploy to' --option staging --option production); then
  echo "deploying to $env"
fi
```

| Exit code | Meaning |
| --- | --- |
| 0 | submitted (a "no" is an answer too) |
| 1 | dismissed; with no inputs, any key does this unless `--dismiss esc` is set |
| 2 | error, explained on stderr |
| 129, 130, 143 | closed by SIGHUP, SIGINT, SIGTERM |

`popup --help` lists every flag, the style words and the keys.

## Notes

- Links are written `[label](scheme:target)` and take any scheme. Mouse
  reporting is never turned on, so the terminal handles clicks on them.
- The pop-up is a centered box sized to its content. `--fill` stretches the
  border to the whole pane instead, which suits a floating pane.
- `--banner-fill` turns the banner into a full-width bar when its style has a
  background. Don't pad it with spaces: those can't follow a resize.
- The pop-up follows the pane size. When rows run out it drops the blank
  lines, then cuts the body, footer and banner short, in that order. Inputs
  scroll.
