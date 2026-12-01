## READY: SVA-12 boss fight, phase two

@mia the second phase is in. Summary:

* **Drones** spawn two at a time, never more than six (`MAX_DRONES = 6` in `boss_fight.gd`).
* **Laser sweep** now telegraphs for 0.4s first.
    * the warning line uses `warn_color`
    * it is skipped on _easy_

> **Note**
> line two of the note

Text with<br>break

### How to check

1. Pull the branch:
   ```sh
   git fetch origin && git checkout boss-phase-two
   ```
2. Run the scene:

   ```sh
   godot --path . scenes/boss.tscn
   ```

3. Watch for the drone cap in the log.

### Results

| Test | Runs | Failed | Time |
|:-----|-----:|-------:|-----:|
| unit | 214 | 0 | 3.1s |
| scene | 12 | 0 | 48s |

- [x] drones capped
- [x] laser telegraph
- [ ] music cue (waits on SVA-14)

<details>
<summary>Log</summary>

```
err: none
```
</details>

Done. Details in [the plan](doc:0193a1b2-0000-7000-8000-000000000001 "Boss plan").
