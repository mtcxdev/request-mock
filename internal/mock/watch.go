package mock

import (
	"context"
	"log"
	"time"
)

// Poll validated snapshots. Invalid edits leave the last valid configuration
// active. A changed host or port requires an explicit restart.
func Watch(ctx context.Context,path string,e *Engine,logger *log.Logger,interval time.Duration){
	ticker:=time.NewTicker(interval);defer ticker.Stop()
	lastError:=""
	for{
		select{
		case <-ctx.Done():return
		case <-ticker.C:
			c,err:=Load(path);if err==nil{err=e.Replace(c)}
			if err!=nil{
				if logger!=nil&&lastError!=err.Error(){logger.Printf("Reload rejected: %q",err.Error())}
				lastError=err.Error()
			}else if lastError!=""{
				if logger!=nil{logger.Print("Configuration reloaded")}
				lastError=""
			}
		}
	}
}
