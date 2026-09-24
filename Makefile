APP     := build/Mailroom.app
DEST    := $(HOME)/Applications/Mailroom.app
LSREG   := /System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister

.PHONY: build app install uninstall test

build:
	go build -o build/mailroom .

test:
	go test ./...

build/AppIcon.icns: macos/appicon.png macos/mkicon/main.go
	rm -rf build/AppIcon.iconset
	mkdir -p build/AppIcon.iconset
	go run ./macos/mkicon macos/appicon.png build/appicon-masked.png
	for s in 16 32 128 256 512; do \
		sips -z $$s $$s build/appicon-masked.png --out build/AppIcon.iconset/icon_$${s}x$${s}.png >/dev/null; \
		sips -z $$((s*2)) $$((s*2)) build/appicon-masked.png --out build/AppIcon.iconset/icon_$${s}x$${s}@2x.png >/dev/null; \
	done
	iconutil -c icns build/AppIcon.iconset -o $@

app: build/AppIcon.icns
	rm -rf $(APP)
	mkdir -p $(APP)/Contents/MacOS $(APP)/Contents/Resources
	cp macos/Info.plist $(APP)/Contents/
	cp build/AppIcon.icns $(APP)/Contents/Resources/
	go build -o $(APP)/Contents/MacOS/mailroom .
	codesign --force --sign - $(APP)

install: app
	-pkill -x mailroom
	rm -rf $(DEST)
	mkdir -p $(dir $(DEST))
	cp -R $(APP) $(DEST)
	$(LSREG) -f $(DEST)
	open $(DEST)

uninstall:
	-pkill -x mailroom
	$(LSREG) -u $(DEST)
	rm -rf $(DEST)
