package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIInitAndValidation(t *testing.T){
	path:=filepath.Join(t.TempDir(),"mock.yaml");var out,errs bytes.Buffer
	if code:=run([]string{"init",path},&out,&errs);code!=0{t.Fatal(code,errs.String())}
	before,err:=os.ReadFile(path);if err!=nil{t.Fatal(err)}
	if code:=run([]string{"init",path},&out,&errs);code!=2{t.Fatal("overwrote existing")}
	after,_:=os.ReadFile(path);if !bytes.Equal(before,after){t.Fatal("content changed")}
	if code:=run([]string{"validate",path},&out,&errs);code!=0{t.Fatal(errs.String())}
	out.Reset();if code:=run([]string{"routes",path,"--json"},&out,&errs);code!=0{t.Fatal(errs.String())}
	var routes []map[string]any;if err:=json.Unmarshal(out.Bytes(),&routes);err!=nil||len(routes)!=4{t.Fatal(out.String(),err)}
	out.Reset();if code:=run([]string{"routes",path},&out,&errs);code!=0||!strings.Contains(out.String(),"GET /health 200"){t.Fatal(out.String())}
}
func TestCLIInvalidArgs(t *testing.T){
	for _,args:=range [][]string{{},{"unknown","x"},{"validate"},{"init","a","b"},{"validate","missing"},{"serve","missing","--port","-1"},{"serve","missing","--bad"},{"routes","missing","extra"}}{
		t.Run(strings.Join(args," "),func(t *testing.T){var out,errs bytes.Buffer;if code:=run(args,&out,&errs);code!=2{t.Fatal(code)}})
	}
}
func TestCLIHelpVersion(t *testing.T){
	for _,arg:=range []string{"--help","--version"}{t.Run(arg,func(t *testing.T){var out,errs bytes.Buffer;if run([]string{arg},&out,&errs)!=0||out.Len()==0{t.Fatal(out.String())}})}
}
func TestRemoteBindOptIn(t *testing.T){
	path:=filepath.Join(t.TempDir(),"mock.yaml")
	if err:=os.WriteFile(path,[]byte("server: {host: 0.0.0.0}\nroutes: [{method: GET, path: /}]"),0600);err!=nil{t.Fatal(err)}
	var out,errs bytes.Buffer;if run([]string{"serve",path},&out,&errs)!=2||!strings.Contains(errs.String(),"--allow-remote"){t.Fatal(errs.String())}
}
