package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log"
	"net/http"
	"net/url"
	"os"
)

func main() {

	token := os.Args[1]    //DFNNsHPYzEdC_TAtggbq
	copyFrom := os.Args[2] //12577552 - core api
	copyTo := os.Args[3]   //12929296 - dummy project

	// Open our jsonFile
	jsonFile, err := os.Open("variables.json")
	// if we os.Open returns an error then handle it
	if err != nil {
		fmt.Println(err)
	}
	fmt.Println("Successfully Opened variables.json")
	// defer the closing of our jsonFile so that we can parse it later on
	defer jsonFile.Close()

	// Variable struct which contains a key
	type Variable struct {
		Key   string `json:"key"`
	}

	// Variables struct which contains
	// an array of variables
	type Variables struct {
		Variables []Variable `json:"variables"`
	}

	// read our opened xmlFile as a byte array.
	byteValue, _ := ioutil.ReadAll(jsonFile)

	// we initialize our Variable array
	var variables Variables

	// we unmarshal our byteArray which contains our
	// jsonFile's content into 'variables' which we defined above
	json.Unmarshal(byteValue, &variables)

	// we iterate through every variable within our variables array
	for i := 0; i < len(variables.Variables); i++ {
		fmt.Println("Variable Key: " + variables.Variables[i].Key)

		//copyFromURL := "https://gitlab.com/api/v4/projects/" + copyFrom + "/variables"
		copyFromURL := "https://gitlab.com/api/v4/projects/" + copyFrom + "/variables/" + variables.Variables[i].Key

		client := &http.Client{}

		req, err := http.NewRequest("GET", copyFromURL, nil)
		if err != nil {
			log.Print(err)
			os.Exit(1)
		}

		req.Header.Set("PRIVATE-TOKEN", token)

		resp, err := client.Do(req)
		if err != nil {
			panic(err)
		}
		defer resp.Body.Close()
		body, err := ioutil.ReadAll(resp.Body)
		fmt.Println("get:\n", string(body))

		type GitlabVars struct {
			VariableType 	string `json:"variable_type"`
			Key   			string `json:"key"`
			Value 			string `json:"value"`
			Protected		bool `json:"protected"`
			Masked			bool `json:"masked"`
		}

		var gvars GitlabVars

		json.Unmarshal([]byte(body), &gvars)
		fmt.Printf("GitlabVars : %+v", gvars)

		copyToURL := "https://gitlab.com/api/v4/projects/" + copyTo + "/variables"

		data := url.Values{}
		data.Set("key", gvars.Key)
		data.Add("value", gvars.Value)

		copyToReq, err := http.NewRequest("POST", copyToURL, bytes.NewBufferString(data.Encode()))
		if err != nil {
			log.Print(err)
			os.Exit(1)
		}
		copyToReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; param=value")
		copyToReq.Header.Set("PRIVATE-TOKEN", token)

		copyToResp, err := client.Do(copyToReq)
		if err != nil {
			log.Print(err)
			os.Exit(1)
		}

		bodyText, err := ioutil.ReadAll(copyToResp.Body)
		s := string(bodyText)

		log.Println(s)

	}
}
