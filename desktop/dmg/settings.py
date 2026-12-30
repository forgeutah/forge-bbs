# How the disk image is laid out: the settings file for dmgbuild
# (https://dmgbuild.readthedocs.io).
#
#   cd desktop
#   dmgbuild -s dmg/settings.py -D app="path/to/Forge BBS.app" "Forge BBS" out.dmg
#
# Run it from desktop/: the picture and the icon are found from there.
#
# dmgbuild writes the window's layout itself. Tauri's own disk image step
# asks Finder to do it, which does nothing on a build machine with nobody
# signed in, so the release workflow builds the app with Tauri and the disk
# image with this.

import os.path

app = defines["app"]  # noqa: F821  (dmgbuild provides "defines")
name = os.path.basename(app)

format = "UDZO"  # compressed
files = [app]
symlinks = {"Applications": "/Applications"}

# The icon of the mounted disk.
icon = os.path.abspath("src-tauri/icons/icon.icns")

# background@2x.png, beside it, is picked up for sharp screens.
background = os.path.abspath("dmg/background.png")

# The picture is 660 by 420. The window is taller by its title bar.
window_rect = ((200, 160), (660, 448))
default_view = "icon-view"
show_toolbar = False
show_status_bar = False
show_pathbar = False
show_sidebar = False
show_tab_view = False
show_icon_preview = False
include_icon_view_settings = True
include_list_view_settings = False

arrange_by = None
icon_size = 128
text_size = 13
label_pos = "bottom"

# Centres, matching the two wells in background.svg.
icon_locations = {
    name: (170, 205),
    "Applications": (490, 205),
}
