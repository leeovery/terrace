# The look every tape sources first: Lee's Ghostty, JetBrains Mono in
# Nordfox, at 108 × 24. A tape sets a height of its own after it, for what
# it shows at its tallest: 34 px a row, and 52 more, kept even for the MP4.
#
# Art is recorded 108 columns wide: 25px JetBrains Mono gives cells of
# 15 × 34 px, so the cells are 1620 px wide, and finalize.sh's 30 px margin
# makes a frame 1680, twice the 840 the README shows it at. The screen is
# 1680 px for 108 columns: C × 15 + 25 + 2 × 16, and a few pixels to spare.
#
# A tape compared with the frames takes Paper's cell instead, 9 × 20 px at
# 15px, setting after it: FontSize 15, WindowBar Colorful, WindowBarSize 30,
# Width C × 9 + 65 and Height R × 20 + 72.

Set Shell "bash"
Set FontFamily "JetBrains Mono"
Set FontSize 25
Set LetterSpacing 0
Set LineHeight 1
Set Width 1680
Set Height 868
Set Padding 16
Set CursorBlink false
Set Framerate 30
Set TypingSpeed 45ms
# Nordfox, Ghostty's own values. The cursor takes the background, so stills
# show no block. termgrid.py theme nordfox prints this line.
Set Theme { "name": "Nordfox", "background": "#2E3440", "foreground": "#CDCECF", "cursor": "#2E3440", "selection": "#3E4A5B", "black": "#3B4252", "red": "#BF616A", "green": "#A3BE8C", "yellow": "#EBCB8B", "blue": "#81A1C1", "magenta": "#B48EAD", "cyan": "#88C0D0", "white": "#E5E9F0", "brightBlack": "#53648D", "brightRed": "#D06F79", "brightGreen": "#B1D196", "brightYellow": "#F0D399", "brightBlue": "#8CAFD2", "brightMagenta": "#C895BF", "brightCyan": "#93CCDC", "brightWhite": "#E7ECF4" }
# The world's prompt, as Wait looks for it on the cursor's line.
Set WaitPattern /❯/
Set WaitTimeout 1m
