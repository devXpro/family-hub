# App icon source

`little-world-source.jpeg` is the original artwork of the app icon: a little world, a small planet with one home (its
window lit), one tree and a path to the door, on a deep blue, framed close; 1024×1024, full bleed, no transparency. It
replaced the "tree of light" on 2026-12-11 (the tree's ~30 glowing dots rippled at small sizes); that artwork, and the
first, wider framing of the little world, are in git history.

The app uses it in two places:

- the Icon Composer document `ios/FamilyHub/Resources/AppIcon.icon` (the iPhone app and the watch app), which has one
  full-bleed layer, `Assets/icon.png`: this artwork as a 1024×1024 PNG without alpha;
- the in-app mark `HubIcon` (`ios/FamilyHub/Resources/Assets.xcassets/HubIcon.imageset/hub-icon.png`, the welcome
  screen and the hub rows): the same artwork as a 264×264 PNG (88 pt at @3x).

Both are made from the original with

```sh
sips -s format png -z 1024 1024 <original> --out ios/FamilyHub/Resources/AppIcon.icon/Assets/icon.png
sips -s format png -z 264 264 <original> --out ios/FamilyHub/Resources/Assets.xcassets/HubIcon.imageset/hub-icon.png
```

To change the icon, replace both files with the new artwork (full bleed, no alpha; iOS applies the corner mask, the
watch the circle, so keep the subject inside the inscribed circle): `icon.json` stays as it is. Keep the new original
here.
