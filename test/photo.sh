#!/bin/bash
# Dana sends Lin a picture, in the demo that iphone.sh has started.
hub=http://localhost:7999
file=$(curl -s -m 20 -u dana@t.i:right --data-binary @"$1" "$hub/api/upload?name=photo.png")
curl -s -m 20 -u dana@t.i:right -H 'Content-Type: application/json' -d "{\"id\":\"n-photo$RANDOM\",\"c\":\"lin\",\"x\":\"\",\"files\":[$file]}" "$hub/api/send"
