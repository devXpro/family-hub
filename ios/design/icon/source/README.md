# App icon source

`tree-of-light-source.jpeg` is the original artwork of the app icon: the family tree of light, 1536×1536, full bleed,
no transparency.

The app uses it through the Icon Composer document `ios/FamilyHub/Resources/AppIcon.icon`, which has one full-bleed
layer, `Assets/icon.png`: this artwork as a 1024×1024 PNG without alpha, made with

```sh
sips -s format png -z 1024 1024 ios/design/icon/source/tree-of-light-source.jpeg \
  --out ios/FamilyHub/Resources/AppIcon.icon/Assets/icon.png
```

To change the icon, replace `Assets/icon.png` with the new artwork (1024×1024 PNG, no alpha, full bleed; iOS applies
the corner mask): one file, `icon.json` stays as it is. Keep the new original here.
