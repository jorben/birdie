; birdie 的 NSIS 钩子：mygo.config.ts 的 windows.installerInclude（docs/m2/01-plan.md §5.6、§8）。
;
; 卸载时，在卸载程序删掉 $INSTDIR 之前（MyGo 已经先关掉了正在运行的 birdie），运行
; birdie.exe --uninstall-cleanup：断开并还原所有接到本地 Daemon 的 Agent、吊销它们的 key，停止并删除
; 本地 Daemon 的任务计划和 bin\，删除管理 header 和桌面端自己的数据；Daemon 的数据目录（provider、
; key、用量）保留。自动更新和安装新版本都不运行卸载程序，不会走到这里。
;
; 用 nsExec 运行，拿到它的输出：失败时把原因显示出来，问要不要照样卸载；静默卸载（/S）照样卸载。

!macro customUnInstall
  IfFileExists "$INSTDIR\birdie.exe" 0 birdie_cleanup_done
  DetailPrint "Restoring the agents and removing the local daemon..."
  nsExec::ExecToStack /TIMEOUT=240000 '"$INSTDIR\birdie.exe" --uninstall-cleanup'
  Pop $0 ; 退出码，或 "error"、"timeout"
  Pop $1 ; 输出
  DetailPrint "$1"
  StrCmp $0 "0" birdie_cleanup_done
  MessageBox MB_YESNO|MB_ICONEXCLAMATION "birdie could not restore the agents or remove the local daemon ($0):$\r$\n$\r$\n$1$\r$\nUninstall anyway?" /SD IDYES IDYES birdie_cleanup_done
  Abort
  birdie_cleanup_done:
!macroend
