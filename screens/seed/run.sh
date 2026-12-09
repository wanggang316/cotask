#!/bin/bash
# run.sh <light|dark>
set -e
M=$1; S=/private/tmp/claude-501/-Users-wanggang-dev-00-cotask/2f21d9af-e31a-5957-a335-bc65c4c9be23/scratchpad/pr112
U=020EDC8E-168E-46A0-9C79-567DB3840354
/Library/Developer/PrivateFrameworks/CoreSimulator.framework/Versions/A/Resources/bin/simctl ui $U appearance $M
R=$S/$M.xcresult; rm -rf $R $S/att-$M; mkdir -p $S/att-$M
cd /Users/wanggang/dev/00/cotask-pr112/apps/ios
TEST_RUNNER_SHOT_MODE=$M xcodebuild -project Cotask.xcodeproj -scheme Cotask -configuration Debug -destination "id=$U" -derivedDataPath $S/dd COTASK_API_BASE_URL='http:/$()/localhost:18190/api' -only-testing:CotaskShots -resultBundlePath $R test 2>&1 | grep -E "error:|TEST (SUCCEEDED|FAILED)" | head -20 || true
xcrun xcresulttool export attachments --path $R --output-path $S/att-$M >/dev/null
python3 - $S/att-$M <<'PY'
import json,sys,os,shutil
d=sys.argv[1]
for t in json.load(open(d+'/manifest.json')):
    for a in t['attachments']:
        n=a['suggestedHumanReadableName']; f=a['exportedFileName']
        if n.startswith(('issue-','chat-','channel-','tree-')):
            base=n.split('_0_')[0]
            ext=os.path.splitext(f)[1] or '.png'
            shutil.copy(d+'/'+f, d+'/'+base+ext); print(base+ext)
PY
